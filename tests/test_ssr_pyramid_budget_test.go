package task

import (
	"errors"
	"fmt"
	"runtime"
	"sort"
	"sync"
	"testing"
	"time"

	impl "gsb/batch69-go-game-ssr-ray-budget"
)

func TestSpawnRejectsDuplicateRayAndUnknownLevel(t *testing.T) {
	w := impl.NewSSRPyramidWalker(ssrBudget())
	openTestLevel(t, w, 0, 2, 256, 1)
	spawnTestRay(t, w, "r1", 0, 0, 32, 1)

	if _, err := w.SpawnRay("r1", 0, 0, 32, 1); !errors.Is(err, impl.ErrRayExists) {
		t.Fatalf("duplicate spawn = %v, want ErrRayExists", err)
	}
	if _, err := w.SpawnRay("r2", 9, 0, 32, 1); !errors.Is(err, impl.ErrLevelMissing) {
		t.Fatalf("spawn on an unknown level = %v, want ErrLevelMissing", err)
	}
	if _, err := w.SpawnRay("r3", 0, -1, 32, 1); !errors.Is(err, impl.ErrInvalidArgument) {
		t.Fatalf("spawn with a negative depth = %v, want ErrInvalidArgument", err)
	}
	if _, err := w.SpawnRay("r4", 0, 0, 0, 1); !errors.Is(err, impl.ErrInvalidArgument) {
		t.Fatalf("spawn with zero max steps = %v, want ErrInvalidArgument", err)
	}
	if _, err := w.SpawnRay("r5", 0, 0, 65, 1); !errors.Is(err, impl.ErrStepBudget) {
		t.Fatalf("spawn with max steps over the limit = %v, want ErrStepBudget", err)
	}
	if _, err := w.SpawnRay("r6", 0, 0, 32, 2); !errors.Is(err, impl.ErrStalePyramid) {
		t.Fatalf("spawn under a stale pyramid = %v, want ErrStalePyramid", err)
	}
	spawnTestRay(t, w, "r2", 0, 0, 32, 1)
	if _, err := w.SpawnRay("r7", 0, 0, 32, 1); !errors.Is(err, impl.ErrLevelCapacity) {
		t.Fatalf("spawn over the level capacity = %v, want ErrLevelCapacity", err)
	}
	if stats := w.Stats(); stats.Rays != 2 || stats.Spawned != 2 || stats.Rejected != 7 {
		t.Fatalf("Stats() = %+v, want two rays and seven rejections", stats)
	}
}

func TestRetireRayAndCloseLevelBoundaries(t *testing.T) {
	w := impl.NewSSRPyramidWalker(ssrBudget())
	openTestLevel(t, w, 0, 4, 256, 1)
	spawnTestRay(t, w, "r1", 0, 0, 32, 1)

	if _, err := w.CloseLevel(0, 1); !errors.Is(err, impl.ErrLevelNotEmpty) {
		t.Fatalf("closing a level that still holds rays = %v, want ErrLevelNotEmpty", err)
	}
	view, err := w.RetireRay("r1", 1)
	if err != nil {
		t.Fatalf("RetireRay: %v", err)
	}
	if view.RayID != "r1" {
		t.Fatalf("RetireRay = %+v, want the retired ray", view)
	}
	rays, err := w.RaysOnLevel(0)
	if err != nil || len(rays) != 0 {
		t.Fatalf("RaysOnLevel = %+v/%v, want no rays", rays, err)
	}
	if _, err := w.RetireRay("r1", 1); !errors.Is(err, impl.ErrRayMissing) {
		t.Fatalf("retiring a missing ray = %v, want ErrRayMissing", err)
	}
	closed, err := w.CloseLevel(0, 1)
	if err != nil {
		t.Fatalf("CloseLevel: %v", err)
	}
	if closed.Open || closed.Level != 0 || closed.Generation != 1 {
		t.Fatalf("CloseLevel = %+v, want a closed level zero", closed)
	}
	if _, ok := w.LevelInfo(0); ok {
		t.Fatal("LevelInfo still reports the closed level")
	}
	if list := w.ListLevels(); len(list) != 0 {
		t.Fatalf("ListLevels() = %+v, want no levels", list)
	}
	if _, err := w.CloseLevel(0, 1); !errors.Is(err, impl.ErrLevelMissing) {
		t.Fatalf("closing a missing level = %v, want ErrLevelMissing", err)
	}
	if _, err := w.CloseLevel(9, 1); !errors.Is(err, impl.ErrLevelMissing) {
		t.Fatalf("closing an unknown level = %v, want ErrLevelMissing", err)
	}
	if stats := w.Stats(); stats.Levels != 0 || stats.Rays != 0 || stats.Closed != 1 || stats.Retired != 1 {
		t.Fatalf("Stats() = %+v, want one closed level and one retired ray", stats)
	}
}

func TestHitCapEnforced(t *testing.T) {
	budget := ssrBudget()
	budget.MaxHits = 2
	w := impl.NewSSRPyramidWalker(budget)
	openTestLevel(t, w, 0, 8, 512, 1)
	for _, id := range []string{"r1", "r2", "r3"} {
		spawnTestRay(t, w, id, 0, 0, 32, 1)
		walkTestRay(t, w, id, 1, 1)
	}
	if _, err := w.RecordHit("r1", 10, 1); err != nil {
		t.Fatalf("RecordHit(r1): %v", err)
	}
	if _, err := w.RecordHit("r2", 20, 1); err != nil {
		t.Fatalf("RecordHit(r2): %v", err)
	}
	if _, err := w.RecordHit("r3", 30, 1); !errors.Is(err, impl.ErrHitCap) {
		t.Fatalf("hit over the cap = %v, want ErrHitCap", err)
	}
	stored, ok := w.RayInfo("r3")
	if !ok || stored.Hit {
		t.Fatalf("RayInfo(r3) = %+v/%v, want no recorded hit", stored, ok)
	}
	if hits := w.HitsUsed(); hits != 2 {
		t.Fatalf("HitsUsed() = %d, want 2", hits)
	}
	if level, ok := w.LevelInfo(0); !ok || level.Hits != 2 {
		t.Fatalf("LevelInfo = %+v/%v, want two hits", level, ok)
	}
	if _, err := w.RecordMiss("r3", 1); err != nil {
		t.Fatalf("RecordMiss(r3): %v", err)
	}
	if resolved, err := w.ResolveRay("r3"); err != nil || !resolved.Resolved || !resolved.Miss {
		t.Fatalf("ResolveRay(r3) = %+v/%v, want the miss published", resolved, err)
	}
	if stats := w.Stats(); stats.Hits != 2 || stats.Misses != 1 {
		t.Fatalf("Stats() = %+v, want two hits and one miss", stats)
	}
}

func TestRayLevelCapsEnforced(t *testing.T) {
	budget := impl.SSRBudget{
		MaxRays:           2,
		MaxLevels:         2,
		MaxStepsPerRay:    8,
		MaxHits:           4,
		MaxComparePerWalk: 64,
	}
	w := impl.NewSSRPyramidWalker(budget)
	openTestLevel(t, w, 0, 1, 64, 1)
	if _, err := w.OpenLevel(1, 3, 64, 1); !errors.Is(err, impl.ErrLevelCapacity) {
		t.Fatalf("level capacity over the ray cap = %v, want ErrLevelCapacity", err)
	}
	openTestLevel(t, w, 1, 2, 64, 1)
	if _, err := w.OpenLevel(0, 1, 64, 1); !errors.Is(err, impl.ErrLevelExists) {
		t.Fatalf("duplicate level = %v, want ErrLevelExists", err)
	}
	if _, err := w.OpenLevel(2, 1, 64, 1); !errors.Is(err, impl.ErrLevelCap) {
		t.Fatalf("level id over the cap = %v, want ErrLevelCap", err)
	}

	spawnTestRay(t, w, "r1", 0, 0, 8, 1)
	if _, err := w.SpawnRay("r2", 0, 0, 8, 1); !errors.Is(err, impl.ErrLevelCapacity) {
		t.Fatalf("spawn into a full level = %v, want ErrLevelCapacity", err)
	}
	spawnTestRay(t, w, "r2", 1, 0, 8, 1)
	if _, err := w.SpawnRay("r3", 1, 0, 8, 1); !errors.Is(err, impl.ErrRayCap) {
		t.Fatalf("spawn over the ray cap = %v, want ErrRayCap", err)
	}
	if _, err := w.RetireRay("r1", 1); err != nil {
		t.Fatalf("RetireRay: %v", err)
	}
	if _, err := w.SpawnRay("r4", 0, 0, 9, 1); !errors.Is(err, impl.ErrStepBudget) {
		t.Fatalf("spawn over the per-ray step limit = %v, want ErrStepBudget", err)
	}
	spawnTestRay(t, w, "r4", 0, 0, 8, 1)
	if _, err := w.SpawnRay("r5", 0, 0, 8, 1); !errors.Is(err, impl.ErrLevelCapacity) {
		t.Fatalf("spawn into a full level after reuse = %v, want ErrLevelCapacity", err)
	}
	if stats := w.Stats(); stats.Levels != 2 || stats.Rays != 2 || stats.Spawned != 3 || stats.Retired != 1 {
		t.Fatalf("Stats() = %+v, want two levels, two rays and three spawns", stats)
	}
}

func TestWideWalkMeetsPyramidBudget(t *testing.T) {
	const levelCount = 16
	for _, total := range []int{40000, 80000} {
		perLevel := total / levelCount
		budget := impl.SSRBudget{
			MaxRays:           total,
			MaxLevels:         levelCount,
			MaxStepsPerRay:    64,
			MaxHits:           total,
			MaxComparePerWalk: 4096,
		}
		w := impl.NewSSRPyramidWalker(budget)

		runtime.GC()
		var before, after runtime.MemStats
		runtime.ReadMemStats(&before)

		for level := 0; level < levelCount; level++ {
			openTestLevel(t, w, level, perLevel, perLevel*64, 1)
		}
		ids := make([]string, total)
		for i := 0; i < total; i++ {
			ids[i] = fmt.Sprintf("ray-%06d", i)
			spawnTestRay(t, w, ids[i], i/perLevel, i%64, 64, 1)
		}

		runtime.GC()
		runtime.ReadMemStats(&after)
		if used := int64(after.HeapAlloc) - int64(before.HeapAlloc); used > 96<<20 {
			t.Fatalf("%d rays use %d bytes, want at most 96 MiB", total, used)
		}

		const probes = 2000
		durations := make([]time.Duration, 0, probes)
		for i := 0; i < probes; i++ {
			start := time.Now()
			result, err := w.WalkRay(ids[i], 1, 1)
			elapsed := time.Since(start)
			if err != nil {
				t.Fatalf("%d rays: WalkRay(%q): %v", total, ids[i], err)
			}
			if result.Compared <= 0 || result.Compared > 4096 {
				t.Fatalf("%d rays: WalkRay compared %d records, want 1..4096", total, result.Compared)
			}
			durations = append(durations, elapsed)
		}
		sort.Slice(durations, func(i, j int) bool { return durations[i] < durations[j] })
		p99 := durations[len(durations)*99/100-1]
		if p99 > 2500*time.Microsecond {
			t.Fatalf("%d rays p99 walk = %v, want at most 2.5ms", total, p99)
		}
		if used := w.StepsUsed(); used != probes {
			t.Fatalf("%d rays: StepsUsed() = %d, want %d", total, used, probes)
		}
		if stats := w.Stats(); stats.Rays != total || stats.Levels != levelCount || stats.Walks != probes {
			t.Fatalf("%d rays: Stats() = %+v, want every ray counted", total, stats)
		}
	}
}

func TestExportLedgerRoundTrip(t *testing.T) {
	w := impl.NewSSRPyramidWalker(ssrBudget())
	openTestLevel(t, w, 0, 8, 512, 1)
	spawnTestRay(t, w, "r1", 0, 8, 32, 1)
	walkTestRay(t, w, "r1", 4, 1)
	if _, err := w.RecordHit("r1", 60, 1); err != nil {
		t.Fatalf("RecordHit: %v", err)
	}
	if _, err := w.ResolveRay("r1"); err != nil {
		t.Fatalf("ResolveRay: %v", err)
	}
	if _, err := w.RebuildPyramid(2); err != nil {
		t.Fatalf("RebuildPyramid: %v", err)
	}
	spawnTestRay(t, w, "r2", 0, 16, 32, 2)
	walkTestRay(t, w, "r2", 2, 2)
	if _, err := w.RecordMiss("r2", 2); err != nil {
		t.Fatalf("RecordMiss: %v", err)
	}
	if _, err := w.ResolveRay("r2"); err != nil {
		t.Fatalf("ResolveRay: %v", err)
	}
	data, err := w.ExportLedger()
	if err != nil {
		t.Fatalf("ExportLedger: %v", err)
	}
	if len(data) == 0 {
		t.Fatal("ExportLedger returned an empty payload")
	}

	target := impl.NewSSRPyramidWalker(impl.SSRBudget{MaxRays: 1, MaxLevels: 1, MaxStepsPerRay: 1, MaxHits: 1, MaxComparePerWalk: 1})
	if err := target.LoadLedger(data); err != nil {
		t.Fatalf("LoadLedger: %v", err)
	}
	if got := target.Budget(); got != ssrBudget() {
		t.Fatalf("Budget after load = %+v, want %+v", got, ssrBudget())
	}
	if generation := target.CurrentPyramid(); generation != 2 {
		t.Fatalf("CurrentPyramid() = %d, want 2", generation)
	}
	level, ok := target.LevelInfo(0)
	if !ok || level.Generation != 2 || level.Rays != 2 || level.StepsUsed != 2 || level.Hits != 0 {
		t.Fatalf("LevelInfo after load = %+v/%v, want generation two with two rays and two steps", level, ok)
	}
	old, ok := target.RayInfo("r1")
	if !ok || old.Generation != 1 || !old.Hit || !old.Resolved || old.Distance != 60 {
		t.Fatalf("RayInfo(r1) = %+v/%v, want the stale resolved hit", old, ok)
	}
	fresh, ok := target.RayInfo("r2")
	if !ok || fresh.Generation != 2 || !fresh.Miss || !fresh.Resolved || fresh.Steps != 2 {
		t.Fatalf("RayInfo(r2) = %+v/%v, want the current resolved miss", fresh, ok)
	}
	if _, err := target.WalkRay("r1", 1, 2); !errors.Is(err, impl.ErrStalePyramid) {
		t.Fatalf("walk of the stale ray after load = %v, want ErrStalePyramid", err)
	}
	if _, err := target.RetireRay("r1", 2); err != nil {
		t.Fatalf("RetireRay after load: %v", err)
	}
	if _, err := target.WalkRay("r2", 1, 2); err != nil {
		t.Fatalf("WalkRay after load: %v", err)
	}
	if used := target.StepsUsed(); used != 3 {
		t.Fatalf("StepsUsed() after load = %d, want 3", used)
	}
	if stats := target.Stats(); stats.Levels != 1 || stats.Rays != 2 || stats.Rebuilds != 1 || stats.Retired != 1 || stats.Resolves != 2 {
		t.Fatalf("Stats() after load = %+v, want rebuilt, retired and resolved history", stats)
	}
}

func TestLoadLedgerRejectsBadPayloadAtomically(t *testing.T) {
	w := impl.NewSSRPyramidWalker(ssrBudget())
	openTestLevel(t, w, 0, 4, 256, 1)
	spawnTestRay(t, w, "keep", 0, 0, 16, 1)
	baseline := w.Budget()
	payloads := [][]byte{
		nil,
		{},
		[]byte("not-a-pyramid-ledger"),
		[]byte("{"),
		[]byte(`{"levels":[],"rays":[]}`),
	}
	for i, payload := range payloads {
		if err := w.LoadLedger(payload); !errors.Is(err, impl.ErrBadLedger) {
			t.Fatalf("LoadLedger(payload %d) = %v, want ErrBadLedger", i, err)
		}
		if got := w.Budget(); got != baseline {
			t.Fatalf("Budget after rejected payload %d = %+v, want the previous bounds", i, got)
		}
		level, ok := w.LevelInfo(0)
		if !ok || !level.Open || level.Rays != 1 {
			t.Fatalf("LevelInfo after rejected payload %d = %+v/%v, want the untouched level", i, level, ok)
		}
		if _, ok := w.RayInfo("keep"); !ok {
			t.Fatalf("rejected payload %d dropped the spawned ray", i)
		}
	}
}

func TestConcurrentDistinctRaysWalkSeparately(t *testing.T) {
	budget := ssrBudget()
	budget.MaxRays = 16
	w := impl.NewSSRPyramidWalker(budget)
	openTestLevel(t, w, 0, 16, 512, 1)
	const writers = 8
	ids := make([]string, writers)
	for i := 0; i < writers; i++ {
		ids[i] = fmt.Sprintf("ray-%d", i)
		spawnTestRay(t, w, ids[i], 0, i, 32, 1)
	}
	var wg sync.WaitGroup
	errs := make([]error, writers)
	for i := 0; i < writers; i++ {
		wg.Add(1)
		go func(n int) {
			defer wg.Done()
			_, errs[n] = w.WalkRay(ids[n], 4, 1)
		}(i)
	}
	wg.Wait()
	for i, err := range errs {
		if err != nil {
			t.Fatalf("writer %d: WalkRay: %v", i, err)
		}
	}
	for _, id := range ids {
		ray, ok := w.RayInfo(id)
		if !ok || ray.Steps != 4 {
			t.Fatalf("RayInfo(%q) = %+v/%v, want four steps", id, ray, ok)
		}
	}
	level, ok := w.LevelInfo(0)
	if !ok || level.StepsUsed != writers*4 {
		t.Fatalf("LevelInfo = %+v/%v, want %d consumed level steps", level, ok, writers*4)
	}
	if used := w.StepsUsed(); used != writers*4 {
		t.Fatalf("StepsUsed() = %d, want %d", used, writers*4)
	}
	if stats := w.Stats(); stats.Walks != writers {
		t.Fatalf("Stats() = %+v, want %d walks", stats, writers)
	}
}
