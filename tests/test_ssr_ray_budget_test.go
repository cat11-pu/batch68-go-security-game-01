package task

import (
	"errors"
	"testing"

	impl "gsb/batch69-go-game-ssr-ray-budget"
)

func ssrBudget() impl.SSRBudget {
	return impl.SSRBudget{
		MaxRays:           64,
		MaxLevels:         4,
		MaxStepsPerRay:    64,
		MaxHits:           32,
		MaxComparePerWalk: 4096,
	}
}

func openTestLevel(t *testing.T, w *impl.SSRPyramidWalker, level, capacity, stepsBudget int, generation uint64) impl.LevelView {
	t.Helper()
	view, err := w.OpenLevel(level, capacity, stepsBudget, generation)
	if err != nil {
		t.Fatalf("OpenLevel(%d,%d,%d,%d): %v", level, capacity, stepsBudget, generation, err)
	}
	return view
}

func spawnTestRay(t *testing.T, w *impl.SSRPyramidWalker, id string, level, startDepth, maxSteps int, generation uint64) impl.RayView {
	t.Helper()
	view, err := w.SpawnRay(id, level, startDepth, maxSteps, generation)
	if err != nil {
		t.Fatalf("SpawnRay(%q,%d,%d,%d,%d): %v", id, level, startDepth, maxSteps, generation, err)
	}
	return view
}

func walkTestRay(t *testing.T, w *impl.SSRPyramidWalker, id string, steps int, generation uint64) impl.WalkResult {
	t.Helper()
	result, err := w.WalkRay(id, steps, generation)
	if err != nil {
		t.Fatalf("WalkRay(%q,%d,%d): %v", id, steps, generation, err)
	}
	return result
}

func TestApplyBudgetAdoptsPyramidLimits(t *testing.T) {
	w := impl.NewSSRPyramidWalker(ssrBudget())
	want := impl.SSRBudget{
		MaxRays:           128,
		MaxLevels:         8,
		MaxStepsPerRay:    96,
		MaxHits:           64,
		MaxComparePerWalk: 2048,
	}
	if err := w.ApplyBudget(want); err != nil {
		t.Fatalf("ApplyBudget: %v", err)
	}
	if got := w.Budget(); got != want {
		t.Fatalf("Budget() = %+v, want %+v", got, want)
	}
	bad := want
	bad.MaxComparePerWalk = 0
	if err := w.ApplyBudget(bad); !errors.Is(err, impl.ErrInvalidArgument) {
		t.Fatalf("ApplyBudget with a zero compare budget = %v, want ErrInvalidArgument", err)
	}
	if got := w.Budget(); got != want {
		t.Fatalf("Budget() after a rejected ApplyBudget = %+v, want the previous bounds %+v", got, want)
	}
	if stats := w.Stats(); stats.Levels != 0 || stats.Rays != 0 || stats.Walks != 0 || stats.Rebuilds != 0 {
		t.Fatalf("Stats() = %+v, want an empty walker", stats)
	}
}

func TestApplyBudgetRejectsInvalidLimits(t *testing.T) {
	base := ssrBudget()
	w := impl.NewSSRPyramidWalker(base)
	cases := []struct {
		name   string
		budget impl.SSRBudget
	}{
		{"zero rays", impl.SSRBudget{MaxRays: 0, MaxLevels: 4, MaxStepsPerRay: 64, MaxHits: 32, MaxComparePerWalk: 4096}},
		{"negative levels", impl.SSRBudget{MaxRays: 64, MaxLevels: -1, MaxStepsPerRay: 64, MaxHits: 32, MaxComparePerWalk: 4096}},
		{"zero steps", impl.SSRBudget{MaxRays: 64, MaxLevels: 4, MaxStepsPerRay: 0, MaxHits: 32, MaxComparePerWalk: 4096}},
		{"zero hits", impl.SSRBudget{MaxRays: 64, MaxLevels: 4, MaxStepsPerRay: 64, MaxHits: 0, MaxComparePerWalk: 4096}},
		{"zero compare", impl.SSRBudget{MaxRays: 64, MaxLevels: 4, MaxStepsPerRay: 64, MaxHits: 32, MaxComparePerWalk: 0}},
	}
	for _, tc := range cases {
		if err := w.ApplyBudget(tc.budget); !errors.Is(err, impl.ErrInvalidArgument) {
			t.Fatalf("ApplyBudget(%s) = %v, want ErrInvalidArgument", tc.name, err)
		}
	}
	if got := w.Budget(); got != base {
		t.Fatalf("Budget() = %+v, want the original bounds %+v", got, base)
	}
	if stats := w.Stats(); stats.Rejected != int64(len(cases)) {
		t.Fatalf("Stats() = %+v, want %d rejections", stats, len(cases))
	}
}

func TestOpenLevelReportsPyramidCapacity(t *testing.T) {
	w := impl.NewSSRPyramidWalker(ssrBudget())
	view := openTestLevel(t, w, 0, 8, 512, 1)
	want := impl.LevelView{
		Level:       0,
		Generation:  1,
		Capacity:    8,
		StepsBudget: 512,
		Open:        true,
	}
	if view != want {
		t.Fatalf("OpenLevel = %+v, want %+v", view, want)
	}
	stored, ok := w.LevelInfo(0)
	if !ok || stored != want {
		t.Fatalf("LevelInfo = %+v/%v, want the opened level", stored, ok)
	}
	list := w.ListLevels()
	if len(list) != 1 || list[0] != want {
		t.Fatalf("ListLevels() = %+v, want the opened level", list)
	}
	if used, ok := w.LevelUsed(0); !ok || used != 0 {
		t.Fatalf("LevelUsed = %d/%v, want 0/true", used, ok)
	}
	if _, ok := w.LevelInfo(9); ok {
		t.Fatal("LevelInfo reports an unknown level")
	}
	if generation := w.CurrentPyramid(); generation != 1 {
		t.Fatalf("CurrentPyramid() = %d, want 1", generation)
	}
	if stats := w.Stats(); stats.Levels != 1 || stats.Opened != 1 || stats.Rays != 0 {
		t.Fatalf("Stats() = %+v, want one opened level", stats)
	}
}

func TestSpawnRayReportsWalkState(t *testing.T) {
	w := impl.NewSSRPyramidWalker(ssrBudget())
	openTestLevel(t, w, 0, 4, 256, 1)
	view := spawnTestRay(t, w, "r1", 0, 16, 32, 1)
	want := impl.RayView{
		RayID:      "r1",
		Level:      0,
		Generation: 1,
		StartDepth: 16,
		MaxSteps:   32,
	}
	if view != want {
		t.Fatalf("SpawnRay = %+v, want %+v", view, want)
	}
	stored, ok := w.RayInfo("r1")
	if !ok || stored != want {
		t.Fatalf("RayInfo = %+v/%v, want the spawned ray", stored, ok)
	}
	list := w.ListRays()
	if len(list) != 1 || list[0] != want {
		t.Fatalf("ListRays() = %+v, want the spawned ray", list)
	}
	levelRays, err := w.RaysOnLevel(0)
	if err != nil || len(levelRays) != 1 || levelRays[0] != want {
		t.Fatalf("RaysOnLevel = %+v/%v, want the spawned ray", levelRays, err)
	}
	level, ok := w.LevelInfo(0)
	if !ok || level.Rays != 1 {
		t.Fatalf("LevelInfo = %+v/%v, want one ray on the level", level, ok)
	}
	if stats := w.Stats(); stats.Rays != 1 || stats.Spawned != 1 || stats.Levels != 1 {
		t.Fatalf("Stats() = %+v, want one ray on one level", stats)
	}
}

func TestWalkRayConsumesStepQuota(t *testing.T) {
	w := impl.NewSSRPyramidWalker(ssrBudget())
	openTestLevel(t, w, 0, 4, 100, 1)
	spawnTestRay(t, w, "r1", 0, 0, 32, 1)

	result := walkTestRay(t, w, "r1", 10, 1)
	if result.RayID != "r1" || result.Level != 0 || result.Generation != 1 {
		t.Fatalf("WalkRay = %+v, want the first ray on level zero", result)
	}
	if result.Steps != 10 || result.Remaining != 22 || result.Hit || result.Miss || result.Resolved {
		t.Fatalf("WalkRay = %+v, want ten steps with twenty-two left and no result yet", result)
	}
	if result.Compared <= 0 || result.Compared > 4096 {
		t.Fatalf("WalkRay compared %d records, want 1..4096", result.Compared)
	}
	stored, ok := w.RayInfo("r1")
	if !ok || stored.Steps != 10 {
		t.Fatalf("RayInfo = %+v/%v, want ten consumed steps", stored, ok)
	}
	level, ok := w.LevelInfo(0)
	if !ok || level.StepsUsed != 10 {
		t.Fatalf("LevelInfo = %+v/%v, want ten consumed level steps", level, ok)
	}
	if used := w.StepsUsed(); used != 10 {
		t.Fatalf("StepsUsed() = %d, want 10", used)
	}

	if _, err := w.WalkRay("r1", 25, 1); !errors.Is(err, impl.ErrStepBudget) {
		t.Fatalf("walk past the per-ray budget = %v, want ErrStepBudget", err)
	}
	if stored, ok := w.RayInfo("r1"); !ok || stored.Steps != 10 {
		t.Fatalf("RayInfo after a rejected walk = %+v/%v, want ten steps", stored, ok)
	}
	if _, err := w.WalkRay("r1", 0, 1); !errors.Is(err, impl.ErrInvalidArgument) {
		t.Fatalf("walk by zero steps = %v, want ErrInvalidArgument", err)
	}
	if result := walkTestRay(t, w, "r1", 22, 1); result.Steps != 32 || result.Remaining != 0 {
		t.Fatalf("WalkRay to the cap = %+v, want 32 steps and nothing left", result)
	}
	if _, err := w.WalkRay("r1", 1, 1); !errors.Is(err, impl.ErrStepBudget) {
		t.Fatalf("walk after reaching the per-ray cap = %v, want ErrStepBudget", err)
	}
	if stats := w.Stats(); stats.Walks != 2 {
		t.Fatalf("Stats() = %+v, want two successful walks", stats)
	}
}

func TestPromoteRayMovesBetweenLevels(t *testing.T) {
	w := impl.NewSSRPyramidWalker(ssrBudget())
	openTestLevel(t, w, 0, 4, 256, 1)
	openTestLevel(t, w, 1, 4, 256, 1)
	spawnTestRay(t, w, "r1", 0, 0, 32, 1)

	view, err := w.PromoteRay("r1", 1, 1)
	if err != nil {
		t.Fatalf("PromoteRay: %v", err)
	}
	if view.Level != 1 || view.RayID != "r1" || view.Generation != 1 {
		t.Fatalf("PromoteRay = %+v, want the ray on level one", view)
	}
	from, ok := w.LevelInfo(0)
	if !ok || from.Rays != 0 {
		t.Fatalf("LevelInfo(0) = %+v/%v, want the ray moved off", from, ok)
	}
	to, ok := w.LevelInfo(1)
	if !ok || to.Rays != 1 {
		t.Fatalf("LevelInfo(1) = %+v/%v, want the ray moved in", to, ok)
	}
	rays, err := w.RaysOnLevel(1)
	if err != nil || len(rays) != 1 || rays[0].RayID != "r1" {
		t.Fatalf("RaysOnLevel(1) = %+v/%v, want r1", rays, err)
	}
	if _, err := w.PromoteRay("r1", 1, 1); !errors.Is(err, impl.ErrInvalidArgument) {
		t.Fatalf("promote onto the same level = %v, want ErrInvalidArgument", err)
	}
	if _, err := w.PromoteRay("r1", 9, 1); !errors.Is(err, impl.ErrLevelMissing) {
		t.Fatalf("promote onto an unknown level = %v, want ErrLevelMissing", err)
	}
	if stats := w.Stats(); stats.Promotes != 1 {
		t.Fatalf("Stats() = %+v, want one promotion", stats)
	}
}

func TestHitMissAndResolveRay(t *testing.T) {
	w := impl.NewSSRPyramidWalker(ssrBudget())
	openTestLevel(t, w, 0, 8, 512, 1)
	spawnTestRay(t, w, "r1", 0, 0, 32, 1)
	walkTestRay(t, w, "r1", 4, 1)

	hit, err := w.RecordHit("r1", 120, 1)
	if err != nil {
		t.Fatalf("RecordHit: %v", err)
	}
	if !hit.Hit || hit.Distance != 120 || hit.Resolved {
		t.Fatalf("RecordHit = %+v, want a recorded hit at distance 120 before resolution", hit)
	}
	level, ok := w.LevelInfo(0)
	if !ok || level.Hits != 1 {
		t.Fatalf("LevelInfo = %+v/%v, want one hit on the level", level, ok)
	}
	if hits := w.HitsUsed(); hits != 1 {
		t.Fatalf("HitsUsed() = %d, want 1", hits)
	}
	resolved, err := w.ResolveRay("r1")
	if err != nil {
		t.Fatalf("ResolveRay: %v", err)
	}
	if !resolved.Resolved || !resolved.Hit {
		t.Fatalf("ResolveRay = %+v, want the hit published", resolved)
	}
	if _, err := w.ResolveRay("r1"); !errors.Is(err, impl.ErrRayResolved) {
		t.Fatalf("resolving twice = %v, want ErrRayResolved", err)
	}
	if _, err := w.WalkRay("r1", 1, 1); !errors.Is(err, impl.ErrRayResolved) {
		t.Fatalf("walking a resolved ray = %v, want ErrRayResolved", err)
	}

	spawnTestRay(t, w, "r2", 0, 0, 32, 1)
	miss, err := w.RecordMiss("r2", 1)
	if err != nil {
		t.Fatalf("RecordMiss: %v", err)
	}
	if !miss.Miss || miss.Hit {
		t.Fatalf("RecordMiss = %+v, want a recorded miss", miss)
	}
	if resolved, err = w.ResolveRay("r2"); err != nil || !resolved.Resolved || !resolved.Miss {
		t.Fatalf("ResolveRay(miss) = %+v/%v, want the miss published", resolved, err)
	}

	spawnTestRay(t, w, "r3", 0, 0, 32, 1)
	if _, err := w.ResolveRay("r3"); !errors.Is(err, impl.ErrRayUnresolved) {
		t.Fatalf("resolving a blank ray = %v, want ErrRayUnresolved", err)
	}
	if stats := w.Stats(); stats.Hits != 1 || stats.Misses != 1 || stats.Resolves != 2 {
		t.Fatalf("Stats() = %+v, want one hit, one miss and two resolutions", stats)
	}
}

func TestWalkRejectsStalePyramidFirst(t *testing.T) {
	w := impl.NewSSRPyramidWalker(ssrBudget())
	openTestLevel(t, w, 0, 4, 512, 1)
	spawnTestRay(t, w, "r1", 0, 0, 32, 1)
	walkTestRay(t, w, "r1", 2, 1)
	if _, err := w.RecordHit("r1", 40, 1); err != nil {
		t.Fatalf("RecordHit: %v", err)
	}
	if _, err := w.ResolveRay("r1"); err != nil {
		t.Fatalf("ResolveRay: %v", err)
	}

	pyramid, err := w.RebuildPyramid(2)
	if err != nil {
		t.Fatalf("RebuildPyramid: %v", err)
	}
	if pyramid.Generation != 2 || pyramid.Levels != 1 || pyramid.Rays != 1 || pyramid.StepsUsed != 0 || pyramid.Hits != 0 {
		t.Fatalf("RebuildPyramid = %+v, want generation two with cleared counters and one stale ray", pyramid)
	}
	level, ok := w.LevelInfo(0)
	if !ok || level.Generation != 2 || level.StepsUsed != 0 || level.Hits != 0 || level.Rays != 1 {
		t.Fatalf("LevelInfo after rebuild = %+v/%v, want a generation two level with one stale ray", level, ok)
	}
	old, ok := w.RayInfo("r1")
	if !ok || old.Generation != 1 || !old.Resolved {
		t.Fatalf("RayInfo = %+v/%v, want the stale resolved ray kept for reconciliation", old, ok)
	}
	if _, err := w.WalkRay("r1", 1, 2); !errors.Is(err, impl.ErrStalePyramid) {
		t.Fatalf("walk of a stale ray = %v, want ErrStalePyramid", err)
	}
	if _, err := w.RecordHit("r1", 50, 2); !errors.Is(err, impl.ErrStalePyramid) {
		t.Fatalf("hit on a stale ray = %v, want ErrStalePyramid", err)
	}
	if _, err := w.RecordMiss("r1", 2); !errors.Is(err, impl.ErrStalePyramid) {
		t.Fatalf("miss on a stale ray = %v, want ErrStalePyramid", err)
	}
	if _, err := w.ResolveRay("r1"); !errors.Is(err, impl.ErrStalePyramid) {
		t.Fatalf("resolve of a stale ray = %v, want ErrStalePyramid", err)
	}
	if _, err := w.PromoteRay("r1", 0, 2); !errors.Is(err, impl.ErrStalePyramid) {
		t.Fatalf("promotion of a stale ray = %v, want ErrStalePyramid", err)
	}
	if _, err := w.SpawnRay("fresh", 0, 0, 16, 1); !errors.Is(err, impl.ErrStalePyramid) {
		t.Fatalf("spawn under the old pyramid = %v, want ErrStalePyramid", err)
	}
	if _, err := w.RetireRay("r1", 2); err != nil {
		t.Fatalf("RetireRay of a stale ray: %v", err)
	}
	if _, ok := w.RayInfo("r1"); ok {
		t.Fatal("RayInfo still reports the retired stale ray")
	}
	spawnTestRay(t, w, "fresh", 0, 0, 16, 2)
	if stats := w.Stats(); stats.Rebuilds != 1 || stats.Retired != 1 || stats.Spawned != 2 {
		t.Fatalf("Stats() = %+v, want one rebuild, one retirement and two spawns", stats)
	}
}

func TestWalkRejectsStepBudgetBeforeLevelQuota(t *testing.T) {
	w := impl.NewSSRPyramidWalker(ssrBudget())
	openTestLevel(t, w, 0, 4, 5, 1)
	spawnTestRay(t, w, "r1", 0, 0, 10, 1)

	if _, err := w.WalkRay("r1", 6, 1); !errors.Is(err, impl.ErrLevelQuota) {
		t.Fatalf("walk past the level quota = %v, want ErrLevelQuota", err)
	}
	if _, err := w.WalkRay("r1", 11, 1); !errors.Is(err, impl.ErrStepBudget) {
		t.Fatalf("walk past both budgets = %v, want ErrStepBudget first", err)
	}
	if stored, ok := w.RayInfo("r1"); !ok || stored.Steps != 0 {
		t.Fatalf("RayInfo after rejected walks = %+v/%v, want zero steps", stored, ok)
	}
	result := walkTestRay(t, w, "r1", 5, 1)
	if result.Steps != 5 || result.Remaining != 5 {
		t.Fatalf("WalkRay = %+v, want five steps with five left", result)
	}
	if _, err := w.WalkRay("r1", 1, 1); !errors.Is(err, impl.ErrLevelQuota) {
		t.Fatalf("walk past the exhausted level quota = %v, want ErrLevelQuota", err)
	}
	if level, ok := w.LevelInfo(0); !ok || level.StepsUsed != 5 {
		t.Fatalf("LevelInfo = %+v/%v, want five consumed level steps", level, ok)
	}
}
