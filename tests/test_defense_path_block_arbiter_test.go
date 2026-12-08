package task

import (
	"errors"
	"reflect"
	"sort"
	"sync"
	"testing"

	impl "gsb/batch68-go-game-dev-02"
)

var defenseCfg = impl.DefenseConfig{
	Width:             5,
	Height:            4,
	Entry:             impl.Point{X: 0, Y: 0},
	Goal:              impl.Point{X: 4, Y: 3},
	BuildCost:         10,
	StartGold:         100,
	MaxPathLength:     20,
	MaxDetourPercent:  25,
	RecomputePerFrame: 2,
	MaxBuilds:         8,
}

func corridorCfg() impl.DefenseConfig {
	return impl.DefenseConfig{
		Width:             5,
		Height:            3,
		Entry:             impl.Point{X: 0, Y: 1},
		Goal:              impl.Point{X: 4, Y: 1},
		BuildCost:         10,
		StartGold:         100,
		MaxPathLength:     10,
		MaxDetourPercent:  100,
		RecomputePerFrame: 1,
		MaxBuilds:         5,
	}
}

func mustNewDefense(t *testing.T, cfg impl.DefenseConfig) *impl.DefensePathBlockArbiter {
	t.Helper()
	arbiter, err := impl.NewDefensePathBlockArbiter(cfg)
	if err != nil {
		t.Fatalf("NewDefensePathBlockArbiter failed: %v", err)
	}
	return arbiter
}

func mustAddMonster(t *testing.T, arbiter *impl.DefensePathBlockArbiter, id string, at impl.Point) {
	t.Helper()
	if err := arbiter.AddMonster(id, at); err != nil {
		t.Fatalf("AddMonster(%q, %+v) failed: %v", id, at, err)
	}
}

func mustBuildTower(t *testing.T, arbiter *impl.DefensePathBlockArbiter, requestID string, at impl.Point) impl.BuildResult {
	t.Helper()
	result, err := arbiter.Build(impl.BuildRequest{RequestID: requestID, Owner: "player", At: at})
	if err != nil {
		t.Fatalf("Build(%q, %+v) failed: %v", requestID, at, err)
	}
	return result
}

func TestNewRejectsInvalidConfig(t *testing.T) {
	cases := []impl.DefenseConfig{
		{Width: 1, Height: 4, Entry: impl.Point{X: 0, Y: 0}, Goal: impl.Point{X: 0, Y: 3}, MaxPathLength: 5, RecomputePerFrame: 1},
		{Width: 4, Height: 4, Entry: impl.Point{X: 4, Y: 0}, Goal: impl.Point{X: 3, Y: 3}, MaxPathLength: 5, RecomputePerFrame: 1},
		{Width: 4, Height: 4, Entry: impl.Point{X: 1, Y: 1}, Goal: impl.Point{X: 1, Y: 1}, MaxPathLength: 5, RecomputePerFrame: 1},
		{Width: 4, Height: 4, Entry: impl.Point{X: 0, Y: 0}, Goal: impl.Point{X: 3, Y: 3}, BuildCost: -1, MaxPathLength: 5, RecomputePerFrame: 1},
		{Width: 4, Height: 4, Entry: impl.Point{X: 0, Y: 0}, Goal: impl.Point{X: 3, Y: 3}, MaxPathLength: 0, RecomputePerFrame: 1},
		{Width: 4, Height: 4, Entry: impl.Point{X: 0, Y: 0}, Goal: impl.Point{X: 3, Y: 3}, MaxPathLength: 5, RecomputePerFrame: 0},
	}
	for _, cfg := range cases {
		if _, err := impl.NewDefensePathBlockArbiter(cfg); !errors.Is(err, impl.ErrInvalidConfig) {
			t.Fatalf("config %+v error = %v, want ErrInvalidConfig", cfg, err)
		}
	}
}

func TestAddMonsterComputesPath(t *testing.T) {
	arbiter := mustNewDefense(t, defenseCfg)
	mustAddMonster(t, arbiter, "m1", impl.Point{X: 0, Y: 0})
	path, ok := arbiter.MonsterPath("m1")
	if !ok {
		t.Fatal("MonsterPath reported no path for a registered monster")
	}
	if len(path) != 8 {
		t.Fatalf("path length = %d, want 8 points for seven steps", len(path))
	}
	if path[0] != (impl.Point{X: 0, Y: 0}) || path[len(path)-1] != defenseCfg.Goal {
		t.Fatalf("path endpoints = %+v/%+v, want entry/goal", path[0], path[len(path)-1])
	}
	if err := arbiter.AddMonster("m1", impl.Point{X: 0, Y: 0}); !errors.Is(err, impl.ErrDuplicateMonster) {
		t.Fatalf("duplicate monster error = %v, want ErrDuplicateMonster", err)
	}
	if err := arbiter.AddMonster("m2", impl.Point{X: 9, Y: 9}); !errors.Is(err, impl.ErrInvalidMonster) {
		t.Fatalf("out-of-grid monster error = %v, want ErrInvalidMonster", err)
	}
}

func TestBuildDeductsGoldAndRegistersTower(t *testing.T) {
	arbiter := mustNewDefense(t, defenseCfg)
	result := mustBuildTower(t, arbiter, "build-1", impl.Point{X: 2, Y: 2})
	if !result.Accepted || result.RolledBack {
		t.Fatalf("result = %+v, want an accepted build", result)
	}
	if result.TowerID != 1 || result.Gold != 90 || arbiter.Gold() != 90 {
		t.Fatalf("tower id/gold = %d/%d/%d, want 1/90/90", result.TowerID, result.Gold, arbiter.Gold())
	}
	towers := arbiter.Towers()
	if len(towers) != 1 || towers[0].At != (impl.Point{X: 2, Y: 2}) || towers[0].Owner != "player" {
		t.Fatalf("towers = %+v, want the committed tower", towers)
	}
	if arbiter.Stats().Builds != 1 {
		t.Fatalf("builds = %d, want 1", arbiter.Stats().Builds)
	}
}

func TestBuildRejectsOccupiedAndReservedCells(t *testing.T) {
	arbiter := mustNewDefense(t, defenseCfg)
	mustBuildTower(t, arbiter, "build-1", impl.Point{X: 2, Y: 2})
	if _, err := arbiter.Build(impl.BuildRequest{RequestID: "build-2", Owner: "player", At: impl.Point{X: 2, Y: 2}}); !errors.Is(err, impl.ErrCellOccupied) {
		t.Fatalf("duplicate cell error = %v, want ErrCellOccupied", err)
	}
	if _, err := arbiter.Build(impl.BuildRequest{RequestID: "build-3", Owner: "player", At: defenseCfg.Entry}); !errors.Is(err, impl.ErrReservedCell) {
		t.Fatalf("entry cell error = %v, want ErrReservedCell", err)
	}
	if _, err := arbiter.Build(impl.BuildRequest{RequestID: "build-4", Owner: "player", At: defenseCfg.Goal}); !errors.Is(err, impl.ErrReservedCell) {
		t.Fatalf("goal cell error = %v, want ErrReservedCell", err)
	}
	mustAddMonster(t, arbiter, "m1", impl.Point{X: 0, Y: 1})
	if _, err := arbiter.Build(impl.BuildRequest{RequestID: "build-5", Owner: "player", At: impl.Point{X: 0, Y: 1}}); !errors.Is(err, impl.ErrCellOccupied) {
		t.Fatalf("monster cell error = %v, want ErrCellOccupied", err)
	}
	if _, err := arbiter.Build(impl.BuildRequest{RequestID: "", Owner: "player", At: impl.Point{X: 1, Y: 3}}); !errors.Is(err, impl.ErrInvalidRequest) {
		t.Fatalf("blank request error = %v, want ErrInvalidRequest", err)
	}
}

func TestBuildRollsBackOnExcessDetour(t *testing.T) {
	cfg := corridorCfg()
	cfg.MaxDetourPercent = 10
	arbiter := mustNewDefense(t, cfg)
	mustAddMonster(t, arbiter, "m1", impl.Point{X: 0, Y: 1})
	before, _ := arbiter.MonsterPath("m1")
	result := mustBuildTower(t, arbiter, "build-1", impl.Point{X: 1, Y: 1})
	if result.Accepted || !result.RolledBack || result.Reason != "detour" {
		t.Fatalf("result = %+v, want a detour rollback", result)
	}
	if arbiter.Gold() != 100 || len(arbiter.Towers()) != 0 {
		t.Fatalf("gold/towers after rollback = %d/%d, want 100/0", arbiter.Gold(), len(arbiter.Towers()))
	}
	after, _ := arbiter.MonsterPath("m1")
	if !reflect.DeepEqual(before, after) {
		t.Fatal("a rolled back build changed the cached monster path")
	}
	if arbiter.Stats().Rollbacks != 1 {
		t.Fatalf("rollbacks = %d, want 1", arbiter.Stats().Rollbacks)
	}
}

func TestBuildRejectsInsufficientGold(t *testing.T) {
	cfg := defenseCfg
	cfg.StartGold = 5
	arbiter := mustNewDefense(t, cfg)
	if _, err := arbiter.Build(impl.BuildRequest{RequestID: "build-1", Owner: "player", At: impl.Point{X: 2, Y: 2}}); !errors.Is(err, impl.ErrInsufficientGold) {
		t.Fatalf("error = %v, want ErrInsufficientGold", err)
	}
	if arbiter.Gold() != 5 || len(arbiter.Towers()) != 0 {
		t.Fatalf("gold/towers = %d/%d, want 5/0", arbiter.Gold(), len(arbiter.Towers()))
	}
}

func TestBuildLimitRejectsExtraTower(t *testing.T) {
	cfg := defenseCfg
	cfg.MaxBuilds = 1
	arbiter := mustNewDefense(t, cfg)
	mustBuildTower(t, arbiter, "build-1", impl.Point{X: 2, Y: 2})
	if _, err := arbiter.Build(impl.BuildRequest{RequestID: "build-2", Owner: "player", At: impl.Point{X: 3, Y: 2}}); !errors.Is(err, impl.ErrBuildLimit) {
		t.Fatalf("error = %v, want ErrBuildLimit", err)
	}
}

func TestDemolishRefundsAndMarksDirty(t *testing.T) {
	arbiter := mustNewDefense(t, corridorCfg())
	mustAddMonster(t, arbiter, "m1", impl.Point{X: 0, Y: 1})
	mustAddMonster(t, arbiter, "m2", impl.Point{X: 0, Y: 2})
	result := mustBuildTower(t, arbiter, "build-1", impl.Point{X: 1, Y: 1})
	before, _ := arbiter.MonsterPath("m1")
	demolished, err := arbiter.Demolish(result.TowerID)
	if err != nil {
		t.Fatalf("Demolish failed: %v", err)
	}
	if !demolished.Accepted || demolished.Gold != 95 || arbiter.Gold() != 95 {
		t.Fatalf("demolish gold = %+v/%d, want 95", demolished, arbiter.Gold())
	}
	if len(arbiter.Towers()) != 0 {
		t.Fatal("demolished tower is still registered")
	}
	if arbiter.DirtyCount() != 2 {
		t.Fatalf("dirty count = %d, want 2", arbiter.DirtyCount())
	}
	after, _ := arbiter.MonsterPath("m1")
	if !reflect.DeepEqual(before, after) {
		t.Fatal("Demolish recomputed the path before the next frame quota")
	}
	if _, err := arbiter.Demolish(99); !errors.Is(err, impl.ErrUnknownTower) {
		t.Fatalf("unknown tower error = %v, want ErrUnknownTower", err)
	}
}

func TestStepEnforcesRecomputeQuota(t *testing.T) {
	cfg := defenseCfg
	cfg.MaxDetourPercent = 100
	arbiter := mustNewDefense(t, cfg)
	for index, point := range []impl.Point{{X: 0, Y: 0}, {X: 0, Y: 1}, {X: 0, Y: 2}, {X: 0, Y: 3}} {
		mustAddMonster(t, arbiter, []string{"m1", "m2", "m3", "m4"}[index], point)
	}
	result := mustBuildTower(t, arbiter, "build-1", impl.Point{X: 2, Y: 2})
	if _, err := arbiter.Demolish(result.TowerID); err != nil {
		t.Fatalf("Demolish failed: %v", err)
	}
	if arbiter.DirtyCount() != 4 {
		t.Fatalf("dirty count = %d, want 4", arbiter.DirtyCount())
	}
	first, err := arbiter.Step()
	if err != nil {
		t.Fatalf("Step failed: %v", err)
	}
	if !reflect.DeepEqual(first.Recalculated, []string{"m1", "m2"}) {
		t.Fatalf("recalculated = %v, want m1 and m2", first.Recalculated)
	}
	if !reflect.DeepEqual(first.Deferred, []string{"m3", "m4"}) {
		t.Fatalf("deferred = %v, want m3 and m4", first.Deferred)
	}
	second, err := arbiter.Step()
	if err != nil {
		t.Fatalf("second Step failed: %v", err)
	}
	if !reflect.DeepEqual(second.Recalculated, []string{"m3", "m4"}) || len(second.Deferred) != 0 {
		t.Fatalf("second report = %+v, want m3/m4 recalculated and none deferred", second)
	}
	if arbiter.DirtyCount() != 0 {
		t.Fatalf("dirty count = %d, want 0", arbiter.DirtyCount())
	}
}

func TestDeferredMonsterKeepsOldPath(t *testing.T) {
	arbiter := mustNewDefense(t, corridorCfg())
	mustAddMonster(t, arbiter, "m1", impl.Point{X: 0, Y: 1})
	mustAddMonster(t, arbiter, "m2", impl.Point{X: 0, Y: 1})
	result := mustBuildTower(t, arbiter, "build-1", impl.Point{X: 1, Y: 1})
	cached, _ := arbiter.MonsterPath("m2")
	if _, err := arbiter.Demolish(result.TowerID); err != nil {
		t.Fatalf("Demolish failed: %v", err)
	}
	report, err := arbiter.Step()
	if err != nil {
		t.Fatalf("Step failed: %v", err)
	}
	if !reflect.DeepEqual(report.Deferred, []string{"m2"}) {
		t.Fatalf("deferred = %v, want m2", report.Deferred)
	}
	deferredPath, _ := arbiter.MonsterPath("m2")
	if !reflect.DeepEqual(deferredPath, cached[1:]) {
		t.Fatalf("deferred path = %+v, want the cached path minus its first cell %+v", deferredPath, cached[1:])
	}
}

func TestStepAdvancesMonstersOneCell(t *testing.T) {
	arbiter := mustNewDefense(t, defenseCfg)
	mustAddMonster(t, arbiter, "m1", impl.Point{X: 0, Y: 0})
	before, _ := arbiter.MonsterPath("m1")
	if _, err := arbiter.Step(); err != nil {
		t.Fatalf("Step failed: %v", err)
	}
	after, _ := arbiter.MonsterPath("m1")
	if !reflect.DeepEqual(after, before[1:]) {
		t.Fatalf("path after one step = %+v, want %+v", after, before[1:])
	}
	if arbiter.Frame() != 1 {
		t.Fatalf("frame = %d, want 1", arbiter.Frame())
	}
}

func TestSnapshotRestoreRoundTrip(t *testing.T) {
	arbiter := mustNewDefense(t, corridorCfg())
	mustAddMonster(t, arbiter, "m1", impl.Point{X: 0, Y: 1})
	mustAddMonster(t, arbiter, "m2", impl.Point{X: 0, Y: 2})
	result := mustBuildTower(t, arbiter, "build-1", impl.Point{X: 1, Y: 1})
	if _, err := arbiter.Demolish(result.TowerID); err != nil {
		t.Fatalf("Demolish failed: %v", err)
	}
	data, err := arbiter.Snapshot()
	if err != nil || len(data) == 0 {
		t.Fatalf("Snapshot = %d bytes/%v, want data", len(data), err)
	}
	restored := mustNewDefense(t, corridorCfg())
	if err := restored.Restore(data); err != nil {
		t.Fatalf("Restore failed: %v", err)
	}
	if restored.Gold() != arbiter.Gold() || restored.DirtyCount() != arbiter.DirtyCount() {
		t.Fatalf("restored gold/dirty = %d/%d, want %d/%d", restored.Gold(), restored.DirtyCount(), arbiter.Gold(), arbiter.DirtyCount())
	}
	if restored.Generation() != arbiter.Generation() || restored.Frame() != arbiter.Frame() {
		t.Fatalf("restored generation/frame = %d/%d, want %d/%d", restored.Generation(), restored.Frame(), arbiter.Generation(), arbiter.Frame())
	}
	for _, id := range []string{"m1", "m2"} {
		originalPath, _ := arbiter.MonsterPath(id)
		restoredPath, ok := restored.MonsterPath(id)
		if !ok || !reflect.DeepEqual(originalPath, restoredPath) {
			t.Fatalf("restored path for %s = %+v/%v, want %+v", id, restoredPath, ok, originalPath)
		}
	}
	originalReport, err := arbiter.Step()
	if err != nil {
		t.Fatalf("original Step failed: %v", err)
	}
	restoredReport, err := restored.Step()
	if err != nil {
		t.Fatalf("restored Step failed: %v", err)
	}
	if !reflect.DeepEqual(originalReport, restoredReport) {
		t.Fatalf("reports = %+v/%+v, want identical results", originalReport, restoredReport)
	}
}

func TestRestoreRejectsMalformedSnapshot(t *testing.T) {
	arbiter := mustNewDefense(t, defenseCfg)
	mustAddMonster(t, arbiter, "m1", impl.Point{X: 0, Y: 0})
	before, _ := arbiter.MonsterPath("m1")
	for _, data := range [][]byte{nil, []byte("{"), []byte(`{"Config":{"Width":1}}`)} {
		if err := arbiter.Restore(data); !errors.Is(err, impl.ErrBadSnapshot) {
			t.Fatalf("Restore(%q) error = %v, want ErrBadSnapshot", string(data), err)
		}
	}
	after, ok := arbiter.MonsterPath("m1")
	if !ok || !reflect.DeepEqual(before, after) || arbiter.Gold() != 100 {
		t.Fatal("a rejected restore changed the arbiter state")
	}
}

func TestConcurrentBuildsSerialize(t *testing.T) {
	arbiter := mustNewDefense(t, defenseCfg)
	const workers = 5
	errs := make([]error, workers)
	accepted := make([]bool, workers)
	var wait sync.WaitGroup
	for worker := 0; worker < workers; worker++ {
		wait.Add(1)
		go func(index int) {
			defer wait.Done()
			result, err := arbiter.Build(impl.BuildRequest{
				RequestID: "build-" + string(rune('a'+index)),
				Owner:     "player",
				At:        impl.Point{X: 2, Y: 2},
			})
			errs[index] = err
			accepted[index] = result.Accepted
		}(worker)
	}
	wait.Wait()
	wins := 0
	for index := 0; index < workers; index++ {
		if errs[index] == nil && accepted[index] {
			wins++
			continue
		}
		if !errors.Is(errs[index], impl.ErrCellOccupied) {
			t.Fatalf("worker %d error = %v, want nil or ErrCellOccupied", index, errs[index])
		}
	}
	if wins != 1 {
		t.Fatalf("accepted builds = %d, want exactly 1", wins)
	}
	if arbiter.Gold() != 90 || len(arbiter.Towers()) != 1 {
		t.Fatalf("gold/towers = %d/%d, want 90/1", arbiter.Gold(), len(arbiter.Towers()))
	}
}

func TestPathCacheGenerationAdvances(t *testing.T) {
	arbiter := mustNewDefense(t, defenseCfg)
	mustAddMonster(t, arbiter, "m1", impl.Point{X: 0, Y: 0})
	if arbiter.Generation() != 0 {
		t.Fatalf("initial generation = %d, want 0", arbiter.Generation())
	}
	result := mustBuildTower(t, arbiter, "build-1", impl.Point{X: 2, Y: 2})
	if arbiter.Generation() != 1 {
		t.Fatalf("generation after build = %d, want 1", arbiter.Generation())
	}
	if _, err := arbiter.Demolish(result.TowerID); err != nil {
		t.Fatalf("Demolish failed: %v", err)
	}
	if arbiter.Generation() != 1 {
		t.Fatalf("generation after demolish = %d, want 1", arbiter.Generation())
	}
	if _, err := arbiter.Step(); err != nil {
		t.Fatalf("Step failed: %v", err)
	}
	if arbiter.Generation() != 2 {
		t.Fatalf("generation after recompute = %d, want 2", arbiter.Generation())
	}
}

func sortedIDs(ids []string) []string {
	out := append([]string(nil), ids...)
	sort.Strings(out)
	return out
}
