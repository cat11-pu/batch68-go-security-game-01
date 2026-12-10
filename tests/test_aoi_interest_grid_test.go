package task

import (
	"errors"
	"fmt"
	"reflect"
	"slices"
	"sync"
	"testing"

	impl "gsb/batch68-go-game-aoi-interest-grid"
)

func testGridConfig() impl.Config {
	return impl.Config{
		MaxEntities:  8,
		MaxObservers: 6,
		MaxCells:     32,
		MaxNeighbors: 12,
		MaxScan:      32,
		CellSize:     4,
	}
}

func newGrid(t *testing.T) *impl.AOIInterestGrid {
	t.Helper()
	return impl.NewAOIInterestGrid(testGridConfig())
}

func spawnEntity(t *testing.T, grid *impl.AOIInterestGrid, entity string, x, y int) impl.EntityView {
	t.Helper()
	view, err := grid.Spawn(entity, x, y)
	if err != nil {
		t.Fatalf("Spawn(%s, %d, %d): %v", entity, x, y, err)
	}
	return view
}

func subscribeObserver(t *testing.T, grid *impl.AOIInterestGrid, observer string, x, y int) impl.SubscribeReceipt {
	t.Helper()
	receipt, err := grid.Subscribe(observer, x, y)
	if err != nil {
		t.Fatalf("Subscribe(%s, %d, %d): %v", observer, x, y, err)
	}
	checkGridScan(t, receipt.Scanned, grid.Config().MaxScan)
	return receipt
}

func moveEntity(t *testing.T, grid *impl.AOIInterestGrid, entity string, x, y int) impl.MoveReceipt {
	t.Helper()
	receipt, err := grid.Move(entity, x, y)
	if err != nil {
		t.Fatalf("Move(%s, %d, %d): %v", entity, x, y, err)
	}
	checkGridScan(t, receipt.Scanned, grid.Config().MaxScan)
	return receipt
}

func queryNeighbors(t *testing.T, grid *impl.AOIInterestGrid, observer string) impl.NeighborView {
	t.Helper()
	view, err := grid.Neighbors(observer)
	if err != nil {
		t.Fatalf("Neighbors(%s): %v", observer, err)
	}
	checkGridScan(t, view.Scanned, grid.Config().MaxScan)
	return view
}

func checkGridScan(t *testing.T, scanned, max int) {
	t.Helper()
	if scanned < 1 || scanned > max {
		t.Fatalf("operation inspected %d cells, want between 1 and %d", scanned, max)
	}
}

func wantGridStrings(t *testing.T, what string, got, want []string) {
	t.Helper()
	if want == nil {
		if len(got) != 0 {
			t.Fatalf("%s = %v, want none", what, got)
		}
		return
	}
	if !slices.Equal(got, want) {
		t.Fatalf("%s = %v, want %v", what, got, want)
	}
}

func wantCells(t *testing.T, what string, got, want []impl.CellView) {
	t.Helper()
	if !slices.Equal(got, want) {
		t.Fatalf("%s = %+v, want %+v", what, got, want)
	}
}

func TestNewGridReportsEmptyState(t *testing.T) {
	grid := impl.NewAOIInterestGrid(testGridConfig())
	if got := grid.Config(); got != testGridConfig() {
		t.Fatalf("Config() = %+v, want %+v", got, testGridConfig())
	}
	if got := grid.Generation(); got != 0 {
		t.Fatalf("Generation() = %d, want 0", got)
	}
	if got := grid.GridGeneration(); got != 1 {
		t.Fatalf("GridGeneration() = %d, want 1", got)
	}
	if got := grid.EntityCount(); got != 0 {
		t.Fatalf("EntityCount() = %d, want 0", got)
	}
	if got := grid.Entities(); len(got) != 0 {
		t.Fatalf("Entities() = %v, want none", got)
	}
	if view, ok := grid.Entity("p-1"); ok || view.Entity != "" {
		t.Fatalf("Entity(p-1) = %+v/%v, want an unknown entity", view, ok)
	}
	if got := grid.ObserverCount(); got != 0 {
		t.Fatalf("ObserverCount() = %d, want 0", got)
	}
	if got := grid.Observers(); len(got) != 0 {
		t.Fatalf("Observers() = %v, want none", got)
	}
	if view, ok := grid.Observer("obs-1"); ok || view.Observer != "" {
		t.Fatalf("Observer(obs-1) = %+v/%v, want an unknown observer", view, ok)
	}
	if got := grid.CellCount(); got != 0 {
		t.Fatalf("CellCount() = %d, want 0", got)
	}
	if got := grid.Cells(); len(got) != 0 {
		t.Fatalf("Cells() = %v, want none", got)
	}
	if view, ok := grid.Cell(0, 0); ok || view.CX != 0 || view.CY != 0 {
		t.Fatalf("Cell(0, 0) = %+v/%v, want no cell", view, ok)
	}
	if got := grid.CellEntities(0, 0); len(got) != 0 {
		t.Fatalf("CellEntities(0, 0) = %v, want none", got)
	}
	if _, err := grid.Neighbors("obs-1"); !errors.Is(err, impl.ErrUnknownObserver) {
		t.Fatalf("Neighbors of an unknown observer = %v, want ErrUnknownObserver", err)
	}
	if _, err := grid.Reorder("obs-1"); !errors.Is(err, impl.ErrUnknownObserver) {
		t.Fatalf("Reorder of an unknown observer = %v, want ErrUnknownObserver", err)
	}
	if view, ok := grid.OpenMove(); ok || view.Entity != "" {
		t.Fatalf("OpenMove() = %+v/%v, want no relocation", view, ok)
	}
	if got := grid.Summary(); got != (impl.Summary{}) {
		t.Fatalf("Summary() = %+v, want zero shape", got)
	}
	if got := grid.Stats(); got != (impl.Stats{}) {
		t.Fatalf("Stats() = %+v, want zero counters", got)
	}
	if got := grid.LastMove(); got != (impl.MoveReceipt{}) {
		t.Fatalf("LastMove() = %+v, want zero", got)
	}
	if got := grid.LastQuery(); got.Observer != "" || got.Scanned != 0 || len(got.Entities) != 0 {
		t.Fatalf("LastQuery() = %+v, want zero", got)
	}
	if got := grid.LastRebuild(); got != (impl.RebuildReport{}) {
		t.Fatalf("LastRebuild() = %+v, want zero", got)
	}
	if got := grid.LastPrune(); got != (impl.PruneReport{}) {
		t.Fatalf("LastPrune() = %+v, want zero", got)
	}
	if err := grid.Validate(); err != nil {
		t.Fatalf("Validate() on an empty grid: %v", err)
	}
}

func TestConfigureBoundsAndReconfigure(t *testing.T) {
	grid := newGrid(t)
	spawnEntity(t, grid, "e-1", 1, 1)
	spawnEntity(t, grid, "e-2", 2, 2)
	subscribeObserver(t, grid, "obs-1", 1, 1)
	subscribeObserver(t, grid, "obs-2", 6, 6)
	tightEntities := testGridConfig()
	tightEntities.MaxEntities = 1
	if err := grid.Configure(tightEntities); !errors.Is(err, impl.ErrConfig) {
		t.Fatalf("Configure below the spawned entities = %v, want ErrConfig", err)
	}
	tightObservers := testGridConfig()
	tightObservers.MaxObservers = 1
	if err := grid.Configure(tightObservers); !errors.Is(err, impl.ErrConfig) {
		t.Fatalf("Configure below the subscribed observers = %v, want ErrConfig", err)
	}
	noCells := testGridConfig()
	noCells.MaxCells = 0
	if err := grid.Configure(noCells); !errors.Is(err, impl.ErrConfig) {
		t.Fatalf("Configure with no cell capacity = %v, want ErrConfig", err)
	}
	noCellSize := testGridConfig()
	noCellSize.CellSize = 0
	if err := grid.Configure(noCellSize); !errors.Is(err, impl.ErrConfig) {
		t.Fatalf("Configure with a zero cell size = %v, want ErrConfig", err)
	}
	if err := grid.Configure(impl.Config{}); !errors.Is(err, impl.ErrConfig) {
		t.Fatalf("Configure with zero bounds = %v, want ErrConfig", err)
	}
	wide := impl.Config{MaxEntities: 10, MaxObservers: 8, MaxCells: 40, MaxNeighbors: 16, MaxScan: 48, CellSize: 4}
	if err := grid.Configure(wide); err != nil {
		t.Fatalf("Configure(%+v): %v", wide, err)
	}
	if got := grid.Config(); got != wide {
		t.Fatalf("Config() = %+v, want %+v", got, wide)
	}
	spawnEntity(t, grid, "e-3", 9, 9)
	stats := grid.Stats()
	if stats.Spawns != 3 || stats.Subscribes != 2 || stats.Rejected != 5 || stats.Revision != 5 {
		t.Fatalf("Stats() = %+v, want three spawns and five rejections", stats)
	}
	if got := grid.Generation(); got != 5 {
		t.Fatalf("Generation() = %d, want 5", got)
	}
	if err := grid.Validate(); err != nil {
		t.Fatalf("Validate(): %v", err)
	}
}

func TestSpawnAndSubscribeIndexCells(t *testing.T) {
	grid := newGrid(t)
	first := spawnEntity(t, grid, "e-1", 1, 1)
	if first != (impl.EntityView{Entity: "e-1", X: 1, Y: 1, CX: 0, CY: 0, Generation: 1, Revision: 1}) {
		t.Fatalf("Spawn(e-1) = %+v, want the first cell at generation one", first)
	}
	spawnEntity(t, grid, "e-2", 6, 6)
	spawnEntity(t, grid, "e-3", 2, 9)
	observer := subscribeObserver(t, grid, "obs-1", 1, 1)
	observer.Scanned = 0
	if observer != (impl.SubscribeReceipt{Observer: "obs-1", X: 1, Y: 1, CX: 0, CY: 0, Generation: 1, Revision: 4}) {
		t.Fatalf("Subscribe(obs-1) = %+v, want the first observer cell", observer)
	}
	subscribeObserver(t, grid, "obs-2", 6, 6)
	wantGridStrings(t, "Entities()", grid.Entities(), []string{"e-1", "e-2", "e-3"})
	if got := grid.EntityCount(); got != 3 {
		t.Fatalf("EntityCount() = %d, want 3", got)
	}
	wantGridStrings(t, "Observers()", grid.Observers(), []string{"obs-1", "obs-2"})
	if got := grid.ObserverCount(); got != 2 {
		t.Fatalf("ObserverCount() = %d, want 2", got)
	}
	if view, ok := grid.Entity("e-2"); !ok || view != (impl.EntityView{Entity: "e-2", X: 6, Y: 6, CX: 1, CY: 1, Generation: 1, Revision: 2}) {
		t.Fatalf("Entity(e-2) = %+v/%v, want the second cell", view, ok)
	}
	if view, ok := grid.Observer("obs-1"); !ok || view != (impl.ObserverView{Observer: "obs-1", X: 1, Y: 1, CX: 0, CY: 0, Generation: 1, Revision: 4}) {
		t.Fatalf("Observer(obs-1) = %+v/%v, want the subscribed observer", view, ok)
	}
	if view, ok := grid.Cell(0, 0); !ok || view != (impl.CellView{Generation: 1, CX: 0, CY: 0, Entities: 1, Observers: 1}) {
		t.Fatalf("Cell(0, 0) = %+v/%v, want one entity and one observer", view, ok)
	}
	if view, ok := grid.Cell(1, 1); !ok || view != (impl.CellView{Generation: 1, CX: 1, CY: 1, Entities: 1, Observers: 1}) {
		t.Fatalf("Cell(1, 1) = %+v/%v, want the second cell", view, ok)
	}
	if view, ok := grid.Cell(0, 2); !ok || view != (impl.CellView{Generation: 1, CX: 0, CY: 2, Entities: 1}) {
		t.Fatalf("Cell(0, 2) = %+v/%v, want the third cell", view, ok)
	}
	wantGridStrings(t, "CellEntities(1, 1)", grid.CellEntities(1, 1), []string{"e-2"})
	wantGridStrings(t, "CellEntities(9, 9)", grid.CellEntities(9, 9), nil)
	wantCells(t, "Cells()", grid.Cells(), []impl.CellView{
		{Generation: 1, CX: 0, CY: 0, Entities: 1, Observers: 1},
		{Generation: 1, CX: 0, CY: 2, Entities: 1},
		{Generation: 1, CX: 1, CY: 1, Entities: 1, Observers: 1},
	})
	if got := grid.CellCount(); got != 3 {
		t.Fatalf("CellCount() = %d, want 3", got)
	}
	neighbors := queryNeighbors(t, grid, "obs-1")
	neighbors.Scanned = 0
	if !reflect.DeepEqual(neighbors, impl.NeighborView{Observer: "obs-1", Entities: []string{"e-1", "e-2"}, CX: 0, CY: 0, Generation: 1, Revision: 5}) {
		t.Fatalf("Neighbors(obs-1) = %+v, want the two entities of the nine-cell window", neighbors)
	}
	if got := grid.LastQuery(); got.Scanned != 9 || got.Observer != "obs-1" {
		t.Fatalf("LastQuery() = %+v, want the observer query", got)
	}
	stats := grid.Stats()
	if stats.Spawns != 3 || stats.Subscribes != 2 || stats.Queries != 1 || stats.Rejected != 0 || stats.Scanned != 9 || stats.Revision != 5 {
		t.Fatalf("Stats() = %+v, want three spawns and one query", stats)
	}
	if got := grid.Summary(); got != (impl.Summary{Entities: 3, Observers: 2, Cells: 3, CellGeneration: 1, Revision: 5}) {
		t.Fatalf("Summary() = %+v, want three entities over three cells", got)
	}
	if err := grid.Validate(); err != nil {
		t.Fatalf("Validate(): %v", err)
	}
}

func TestMoveUpdatesEntityPosition(t *testing.T) {
	grid := newGrid(t)
	spawnEntity(t, grid, "e-1", 1, 1)
	spawnEntity(t, grid, "e-2", 2, 2)
	receipt := moveEntity(t, grid, "e-1", 9, 9)
	receipt.Scanned = 0
	if receipt != (impl.MoveReceipt{Entity: "e-1", FromX: 1, FromY: 1, ToX: 9, ToY: 9, FromCX: 0, FromCY: 0, ToCX: 2, ToCY: 2, Generation: 1, Revision: 3}) {
		t.Fatalf("Move(e-1) = %+v, want the entity relocated at revision 3", receipt)
	}
	if view, ok := grid.Entity("e-1"); !ok || view != (impl.EntityView{Entity: "e-1", X: 9, Y: 9, CX: 2, CY: 2, Generation: 1, Revision: 3}) {
		t.Fatalf("Entity(e-1) = %+v/%v, want the new position", view, ok)
	}
	if view, ok := grid.Entity("e-2"); !ok || view != (impl.EntityView{Entity: "e-2", X: 2, Y: 2, CX: 0, CY: 0, Generation: 1, Revision: 2}) {
		t.Fatalf("Entity(e-2) = %+v/%v, want the untouched entity", view, ok)
	}
	lastMove := grid.LastMove()
	lastMove.Scanned = 0
	if lastMove != receipt {
		t.Fatalf("LastMove() = %+v, want %+v", lastMove, receipt)
	}
	stats := grid.Stats()
	if stats.Spawns != 2 || stats.Moves != 1 || stats.Revision != 3 {
		t.Fatalf("Stats() = %+v, want one move", stats)
	}
	if err := grid.Validate(); err != nil {
		t.Fatalf("Validate(): %v", err)
	}
}

func TestNeighborsAndReorderKeepMembership(t *testing.T) {
	grid := newGrid(t)
	spawnEntity(t, grid, "e-1", 1, 1)
	spawnEntity(t, grid, "e-2", 2, 2)
	spawnEntity(t, grid, "e-3", 6, 6)
	spawnEntity(t, grid, "e-4", 9, 2)
	subscribeObserver(t, grid, "obs-1", 1, 1)
	subscribeObserver(t, grid, "obs-2", 6, 6)
	first := queryNeighbors(t, grid, "obs-1")
	if !slices.Equal(first.Entities, []string{"e-1", "e-2", "e-3"}) || first.Scanned != 9 {
		t.Fatalf("Neighbors(obs-1) = %+v, want the nine-cell window", first)
	}
	second := queryNeighbors(t, grid, "obs-2")
	if !slices.Equal(second.Entities, []string{"e-1", "e-2", "e-3", "e-4"}) {
		t.Fatalf("Neighbors(obs-2) = %+v, want all four entities", second)
	}
	report, err := grid.Reorder("obs-2")
	if err != nil {
		t.Fatalf("Reorder(obs-2): %v", err)
	}
	checkGridScan(t, report.Scanned, grid.Config().MaxScan)
	if report.Observer != "obs-2" || report.Neighbors != 4 || report.Revision != 6 {
		t.Fatalf("Reorder(obs-2) = %+v, want four neighbours at revision 6", report)
	}
	again := queryNeighbors(t, grid, "obs-2")
	if !slices.Equal(again.Entities, second.Entities) {
		t.Fatalf("Neighbors(obs-2) after reorder = %v, want the same membership %v", again.Entities, second.Entities)
	}
	unchanged := queryNeighbors(t, grid, "obs-1")
	if !slices.Equal(unchanged.Entities, first.Entities) {
		t.Fatalf("Neighbors(obs-1) after another observer reorder = %v, want %v", unchanged.Entities, first.Entities)
	}
	stats := grid.Stats()
	if stats.Queries != 4 || stats.Reorders != 1 || stats.Revision != 6 {
		t.Fatalf("Stats() = %+v, want four queries and one reorder", stats)
	}
	if err := grid.Validate(); err != nil {
		t.Fatalf("Validate(): %v", err)
	}
}

func TestRebuildGridRechunksExistingCells(t *testing.T) {
	grid := newGrid(t)
	report, err := grid.RebuildGrid(2)
	if err != nil {
		t.Fatalf("RebuildGrid(2): %v", err)
	}
	if report.Scanned < 0 || report.Scanned > grid.Config().MaxScan {
		t.Fatalf("RebuildGrid inspected %d cells, want within the scan budget", report.Scanned)
	}
	report.Scanned = 0
	if report != (impl.RebuildReport{Generation: 2, CellSize: 2, Revision: 1}) {
		t.Fatalf("RebuildGrid(2) = %+v, want an empty grid at generation two", report)
	}
	if got := grid.GridGeneration(); got != 2 {
		t.Fatalf("GridGeneration() = %d, want 2", got)
	}
	spawnEntity(t, grid, "e-1", 3, 4)
	spawnEntity(t, grid, "e-2", 5, 4)
	subscribeObserver(t, grid, "obs-1", 3, 4)
	if view, ok := grid.Cell(1, 2); !ok || view != (impl.CellView{Generation: 2, CX: 1, CY: 2, Entities: 1, Observers: 1}) {
		t.Fatalf("Cell(1, 2) = %+v/%v, want the new cell size", view, ok)
	}
	neighbors := queryNeighbors(t, grid, "obs-1")
	if !slices.Equal(neighbors.Entities, []string{"e-1", "e-2"}) || neighbors.Generation != 2 {
		t.Fatalf("Neighbors(obs-1) = %+v, want the two entities of the new generation", neighbors)
	}
	if got := grid.LastRebuild(); got.Generation != 2 || got.CellSize != 2 {
		t.Fatalf("LastRebuild() = %+v, want generation two with cell size two", got)
	}
	stats := grid.Stats()
	if stats.Rebuilds != 1 || stats.Spawns != 2 || stats.Subscribes != 1 {
		t.Fatalf("Stats() = %+v, want one rebuild over two spawns", stats)
	}
	if err := grid.Validate(); err != nil {
		t.Fatalf("Validate(): %v", err)
	}
}

func TestTwoPhaseMoveCommitsAndAborts(t *testing.T) {
	grid := newGrid(t)
	spawnEntity(t, grid, "e-1", 1, 1)
	spawnEntity(t, grid, "e-2", 2, 2)
	view, err := grid.BeginMove("e-1", 9, 9)
	if err != nil {
		t.Fatalf("BeginMove(e-1): %v", err)
	}
	checkGridScan(t, view.Scanned, grid.Config().MaxScan)
	view.Scanned = 0
	if view != (impl.MoveView{Entity: "e-1", FromCX: 0, FromCY: 0, ToCX: 2, ToCY: 2, Generation: 1, Revision: 3}) {
		t.Fatalf("BeginMove(e-1) = %+v, want the captured cells", view)
	}
	if got, ok := grid.OpenMove(); !ok || got != view {
		t.Fatalf("OpenMove() = %+v/%v, want the open relocation", got, ok)
	}
	report, err := grid.CommitMove("e-1")
	if err != nil {
		t.Fatalf("CommitMove(e-1): %v", err)
	}
	checkGridScan(t, report.Scanned, grid.Config().MaxScan)
	report.Scanned = 0
	if report != (impl.MoveReport{Entity: "e-1", FromX: 1, FromY: 1, ToX: 9, ToY: 9, FromCX: 0, FromCY: 0, ToCX: 2, ToCY: 2, Generation: 1, Committed: true, Revision: 4}) {
		t.Fatalf("CommitMove(e-1) = %+v, want the committed relocation", report)
	}
	if got, ok := grid.OpenMove(); ok || got.Entity != "" {
		t.Fatalf("OpenMove() after commit = %+v/%v, want no relocation", got, ok)
	}
	second, err := grid.BeginMove("e-2", 5, 5)
	if err != nil {
		t.Fatalf("BeginMove(e-2): %v", err)
	}
	second.Scanned = 0
	if second != (impl.MoveView{Entity: "e-2", FromCX: 0, FromCY: 0, ToCX: 1, ToCY: 1, Generation: 1, Revision: 5}) {
		t.Fatalf("BeginMove(e-2) = %+v, want the second relocation", second)
	}
	aborted, err := grid.AbortMove("e-2")
	if err != nil {
		t.Fatalf("AbortMove(e-2): %v", err)
	}
	if aborted.Scanned < 1 || aborted.Scanned > grid.Config().MaxScan {
		t.Fatalf("AbortMove inspected %d cells, want within the budget", aborted.Scanned)
	}
	aborted.Scanned = 0
	if aborted != (impl.MoveReport{Entity: "e-2", FromX: 2, FromY: 2, ToX: 2, ToY: 2, FromCX: 0, FromCY: 0, ToCX: 0, ToCY: 0, Generation: 1, Aborted: true, Revision: 6}) {
		t.Fatalf("AbortMove(e-2) = %+v, want the relocation aborted", aborted)
	}
	if view, ok := grid.Entity("e-2"); !ok || view.X != 2 || view.Y != 2 {
		t.Fatalf("Entity(e-2) = %+v/%v, want the entity kept in place", view, ok)
	}
	stats := grid.Stats()
	if stats.Begins != 2 || stats.Commits != 1 || stats.Aborts != 1 || stats.Moves != 1 || stats.Revision != 6 {
		t.Fatalf("Stats() = %+v, want one committed and one aborted move", stats)
	}
	if err := grid.Validate(); err != nil {
		t.Fatalf("Validate(): %v", err)
	}
}

func TestDespawnUnsubscribeAndPrune(t *testing.T) {
	grid := newGrid(t)
	spawnEntity(t, grid, "e-1", 1, 1)
	spawnEntity(t, grid, "e-2", 9, 9)
	subscribeObserver(t, grid, "obs-1", 1, 1)
	subscribeObserver(t, grid, "obs-2", 9, 9)
	despawn, err := grid.Despawn("e-2")
	if err != nil {
		t.Fatalf("Despawn(e-2): %v", err)
	}
	checkGridScan(t, despawn.Scanned, grid.Config().MaxScan)
	despawn.Scanned = 0
	if despawn != (impl.DespawnReport{Entity: "e-2", CX: 2, CY: 2, Generation: 1, Revision: 5}) {
		t.Fatalf("Despawn(e-2) = %+v, want the second cell removed", despawn)
	}
	unsub, err := grid.Unsubscribe("obs-2")
	if err != nil {
		t.Fatalf("Unsubscribe(obs-2): %v", err)
	}
	checkGridScan(t, unsub.Scanned, grid.Config().MaxScan)
	unsub.Scanned = 0
	if unsub != (impl.UnsubscribeReport{Observer: "obs-2", CX: 2, CY: 2, Generation: 1, Revision: 6}) {
		t.Fatalf("Unsubscribe(obs-2) = %+v, want the observer removed", unsub)
	}
	pruned, err := grid.Prune()
	if err != nil {
		t.Fatalf("Prune(): %v", err)
	}
	checkGridScan(t, pruned.Scanned, grid.Config().MaxScan)
	pruned.Scanned = 0
	if pruned != (impl.PruneReport{Before: 2, After: 1, Dropped: 1, Revision: 7}) {
		t.Fatalf("Prune() = %+v, want the empty cell evicted", pruned)
	}
	lastPrune := grid.LastPrune()
	lastPrune.Scanned = 0
	if lastPrune != pruned {
		t.Fatalf("LastPrune() = %+v, want %+v", lastPrune, pruned)
	}
	wantGridStrings(t, "Entities()", grid.Entities(), []string{"e-1"})
	wantGridStrings(t, "Observers()", grid.Observers(), []string{"obs-1"})
	if got := grid.CellCount(); got != 1 {
		t.Fatalf("CellCount() = %d, want 1", got)
	}
	if view, ok := grid.Cell(2, 2); ok || view.CX != 2 {
		t.Fatalf("Cell(2, 2) = %+v/%v, want the evicted cell gone", view, ok)
	}
	stats := grid.Stats()
	if stats.Despawns != 1 || stats.Unsubscribes != 1 || stats.Prunes != 1 || stats.Revision != 7 {
		t.Fatalf("Stats() = %+v, want one despawn, one unsubscribe and one prune", stats)
	}
	if err := grid.Validate(); err != nil {
		t.Fatalf("Validate(): %v", err)
	}
}

func TestRejectMalformedSpawnsAndSubscriptions(t *testing.T) {
	grid := newGrid(t)
	if _, err := grid.Spawn("", 1, 1); !errors.Is(err, impl.ErrArgument) {
		t.Fatalf("Spawn with an empty entity = %v, want ErrArgument", err)
	}
	spawnEntity(t, grid, "e-1", 1, 1)
	if _, err := grid.Spawn("e-1", 2, 2); !errors.Is(err, impl.ErrDuplicateEntity) {
		t.Fatalf("repeated Spawn = %v, want ErrDuplicateEntity", err)
	}
	if _, err := grid.Subscribe("", 1, 1); !errors.Is(err, impl.ErrArgument) {
		t.Fatalf("Subscribe with an empty observer = %v, want ErrArgument", err)
	}
	subscribeObserver(t, grid, "obs-1", 1, 1)
	if _, err := grid.Subscribe("obs-1", 2, 2); !errors.Is(err, impl.ErrDuplicateObserver) {
		t.Fatalf("repeated Subscribe = %v, want ErrDuplicateObserver", err)
	}
	if _, err := grid.Despawn(""); !errors.Is(err, impl.ErrArgument) {
		t.Fatalf("Despawn with an empty entity = %v, want ErrArgument", err)
	}
	if _, err := grid.Despawn("ghost"); !errors.Is(err, impl.ErrUnknownEntity) {
		t.Fatalf("Despawn of an unknown entity = %v, want ErrUnknownEntity", err)
	}
	if _, err := grid.Unsubscribe(""); !errors.Is(err, impl.ErrArgument) {
		t.Fatalf("Unsubscribe with an empty observer = %v, want ErrArgument", err)
	}
	if _, err := grid.Unsubscribe("ghost"); !errors.Is(err, impl.ErrUnknownObserver) {
		t.Fatalf("Unsubscribe of an unknown observer = %v, want ErrUnknownObserver", err)
	}
	if _, err := grid.Neighbors("ghost"); !errors.Is(err, impl.ErrUnknownObserver) {
		t.Fatalf("Neighbors of an unknown observer = %v, want ErrUnknownObserver", err)
	}
	if _, err := grid.Reorder("ghost"); !errors.Is(err, impl.ErrUnknownObserver) {
		t.Fatalf("Reorder of an unknown observer = %v, want ErrUnknownObserver", err)
	}
	stats := grid.Stats()
	if stats.Spawns != 1 || stats.Subscribes != 1 || stats.Rejected != 10 || stats.Revision != 2 {
		t.Fatalf("Stats() = %+v, want one spawn, one subscription and ten rejections", stats)
	}
	if err := grid.Validate(); err != nil {
		t.Fatalf("Validate(): %v", err)
	}
}

func TestRejectMalformedMoves(t *testing.T) {
	grid := newGrid(t)
	spawnEntity(t, grid, "e-1", 1, 1)
	spawnEntity(t, grid, "e-2", 2, 2)
	if _, err := grid.Move("", 3, 3); !errors.Is(err, impl.ErrArgument) {
		t.Fatalf("Move with an empty entity = %v, want ErrArgument", err)
	}
	if _, err := grid.Move("ghost", 3, 3); !errors.Is(err, impl.ErrUnknownEntity) {
		t.Fatalf("Move of an unknown entity = %v, want ErrUnknownEntity", err)
	}
	if _, err := grid.BeginMove("", 3, 3); !errors.Is(err, impl.ErrArgument) {
		t.Fatalf("BeginMove with an empty entity = %v, want ErrArgument", err)
	}
	if _, err := grid.BeginMove("ghost", 3, 3); !errors.Is(err, impl.ErrUnknownEntity) {
		t.Fatalf("BeginMove of an unknown entity = %v, want ErrUnknownEntity", err)
	}
	if _, err := grid.BeginMove("e-1", 9, 9); err != nil {
		t.Fatalf("BeginMove(e-1): %v", err)
	}
	if _, err := grid.BeginMove("e-2", 5, 5); !errors.Is(err, impl.ErrMoveBusy) {
		t.Fatalf("second BeginMove while one is open = %v, want ErrMoveBusy", err)
	}
	if _, err := grid.CommitMove("ghost"); !errors.Is(err, impl.ErrUnknownEntity) {
		t.Fatalf("CommitMove for an unknown entity = %v, want ErrUnknownEntity", err)
	}
	if _, err := grid.CommitMove("e-2"); !errors.Is(err, impl.ErrNoMove) {
		t.Fatalf("CommitMove for another entity = %v, want ErrNoMove", err)
	}
	if _, err := grid.AbortMove("e-2"); !errors.Is(err, impl.ErrNoMove) {
		t.Fatalf("AbortMove for another entity = %v, want ErrNoMove", err)
	}
	if _, err := grid.AbortMove("e-1"); err != nil {
		t.Fatalf("AbortMove(e-1): %v", err)
	}
	if _, err := grid.CommitMove("e-1"); !errors.Is(err, impl.ErrNoMove) {
		t.Fatalf("CommitMove after an abort = %v, want ErrNoMove", err)
	}
	if _, err := grid.CommitMove(""); !errors.Is(err, impl.ErrArgument) {
		t.Fatalf("CommitMove with an empty entity = %v, want ErrArgument", err)
	}
	stats := grid.Stats()
	if stats.Begins != 1 || stats.Aborts != 1 || stats.Moves != 0 || stats.Rejected != 10 || stats.Revision != 4 {
		t.Fatalf("Stats() = %+v, want one begun and aborted relocation", stats)
	}
	if err := grid.Validate(); err != nil {
		t.Fatalf("Validate(): %v", err)
	}
}

func TestEntityObserverAndNeighborQuotas(t *testing.T) {
	cfg := impl.Config{MaxEntities: 3, MaxObservers: 2, MaxCells: 16, MaxNeighbors: 1, MaxScan: 16, CellSize: 4}
	grid := impl.NewAOIInterestGrid(cfg)
	spawnEntity(t, grid, "e-1", 1, 1)
	spawnEntity(t, grid, "e-2", 2, 2)
	spawnEntity(t, grid, "e-3", 3, 3)
	if _, err := grid.Spawn("e-4", 4, 4); !errors.Is(err, impl.ErrEntityLimit) {
		t.Fatalf("Spawn past the entity capacity = %v, want ErrEntityLimit", err)
	}
	subscribeObserver(t, grid, "obs-1", 1, 1)
	subscribeObserver(t, grid, "obs-2", 2, 2)
	if _, err := grid.Subscribe("obs-3", 3, 3); !errors.Is(err, impl.ErrObserverLimit) {
		t.Fatalf("Subscribe past the observer capacity = %v, want ErrObserverLimit", err)
	}
	neighbors := queryNeighbors(t, grid, "obs-1")
	if !slices.Equal(neighbors.Entities, []string{"e-1"}) {
		t.Fatalf("Neighbors(obs-1) = %v, want the capped first neighbour", neighbors.Entities)
	}
	stats := grid.Stats()
	if stats.Spawns != 3 || stats.Subscribes != 2 || stats.Rejected != 2 || stats.Revision != 5 {
		t.Fatalf("Stats() = %+v, want five accepted writes and two rejections", stats)
	}
	if got := grid.Summary(); got != (impl.Summary{Entities: 3, Observers: 2, Cells: 1, CellGeneration: 1, Revision: 5}) {
		t.Fatalf("Summary() = %+v, want three entities in one cell", got)
	}
	if err := grid.Validate(); err != nil {
		t.Fatalf("Validate(): %v", err)
	}
}

func TestCellQuotaAndScanBudget(t *testing.T) {
	cfg := impl.Config{MaxEntities: 4, MaxObservers: 2, MaxCells: 1, MaxNeighbors: 4, MaxScan: 16, CellSize: 4}
	grid := impl.NewAOIInterestGrid(cfg)
	spawnEntity(t, grid, "e-1", 1, 1)
	if _, err := grid.Spawn("e-2", 9, 9); !errors.Is(err, impl.ErrCellLimit) {
		t.Fatalf("Spawn into a new cell past the cell capacity = %v, want ErrCellLimit", err)
	}
	if view, ok := grid.Entity("e-2"); ok || view.Entity != "" {
		t.Fatalf("Entity(e-2) = %+v/%v, want the rejected spawn absent", view, ok)
	}
	rebuild, err := grid.RebuildGrid(2)
	if err != nil {
		t.Fatalf("RebuildGrid(2): %v", err)
	}
	if rebuild.Scanned < 0 || rebuild.Scanned > cfg.MaxScan {
		t.Fatalf("RebuildGrid inspected %d cells, want within %d", rebuild.Scanned, cfg.MaxScan)
	}
	if rebuild.Entities != 1 || rebuild.Generation != 2 || rebuild.CellSize != 2 {
		t.Fatalf("RebuildGrid(2) = %+v, want one entity at generation two", rebuild)
	}
	subscribeObserver(t, grid, "obs-1", 1, 1)
	neighbors := queryNeighbors(t, grid, "obs-1")
	if !slices.Equal(neighbors.Entities, []string{"e-1"}) || neighbors.Scanned != 9 {
		t.Fatalf("Neighbors(obs-1) = %+v, want the single entity over nine cells", neighbors)
	}
	if got := grid.Stats().Scanned; got != 9 {
		t.Fatalf("Stats().Scanned = %d, want the query's 9", got)
	}
	if got := grid.Stats().Rejected; got != 1 {
		t.Fatalf("Stats().Rejected = %d, want 1", got)
	}
	if err := grid.Validate(); err != nil {
		t.Fatalf("Validate(): %v", err)
	}
}

func TestSnapshotRestoreRoundTrip(t *testing.T) {
	source := newGrid(t)
	spawnEntity(t, source, "e-1", 1, 1)
	spawnEntity(t, source, "e-2", 6, 6)
	subscribeObserver(t, source, "obs-1", 1, 1)
	data, err := source.Snapshot()
	if err != nil {
		t.Fatalf("Snapshot: %v", err)
	}
	if len(data) < 2 {
		t.Fatalf("Snapshot returned %d bytes, want a complete payload", len(data))
	}
	fresh := impl.NewAOIInterestGrid(impl.Config{MaxEntities: 10, MaxObservers: 8, MaxCells: 40, MaxNeighbors: 16, MaxScan: 48, CellSize: 2})
	if err := fresh.Restore(data); err != nil {
		t.Fatalf("Restore: %v", err)
	}
	if got := fresh.Config(); got != testGridConfig() {
		t.Fatalf("Config() after restore = %+v, want the snapshot bounds", got)
	}
	if got := fresh.Generation(); got != 3 {
		t.Fatalf("Generation() after restore = %d, want 3", got)
	}
	if got := fresh.GridGeneration(); got != 1 {
		t.Fatalf("GridGeneration() after restore = %d, want 1", got)
	}
	if view, ok := fresh.Entity("e-2"); !ok || view != (impl.EntityView{Entity: "e-2", X: 6, Y: 6, CX: 1, CY: 1, Generation: 1, Revision: 2}) {
		t.Fatalf("Entity(e-2) after restore = %+v/%v, want the second entity", view, ok)
	}
	if view, ok := fresh.Cell(0, 0); !ok || view.Entities != 1 || view.Observers != 1 {
		t.Fatalf("Cell(0, 0) after restore = %+v/%v, want the first cell rebuilt", view, ok)
	}
	neighbors := queryNeighbors(t, fresh, "obs-1")
	if !slices.Equal(neighbors.Entities, []string{"e-1", "e-2"}) {
		t.Fatalf("Neighbors(obs-1) after restore = %v, want both entities", neighbors.Entities)
	}
	stats := fresh.Stats()
	if stats.Restores != 1 || stats.Spawns != 2 || stats.Subscribes != 1 || stats.Revision != 3 {
		t.Fatalf("Stats() after restore = %+v, want the snapshot counters plus one restore", stats)
	}
	spawnEntity(t, fresh, "e-3", 9, 1)
	if got := fresh.CellCount(); got != 3 {
		t.Fatalf("CellCount() after restore and one spawn = %d, want 3", got)
	}
	if err := fresh.Validate(); err != nil {
		t.Fatalf("Validate(): %v", err)
	}
}

func TestSnapshotRestoreRejectsMalformedPayloads(t *testing.T) {
	source := newGrid(t)
	spawnEntity(t, source, "e-1", 1, 1)
	subscribeObserver(t, source, "obs-1", 1, 1)
	data, err := source.Snapshot()
	if err != nil {
		t.Fatalf("Snapshot: %v", err)
	}
	fresh := impl.NewAOIInterestGrid(testGridConfig())
	if err := fresh.Restore(data); err != nil {
		t.Fatalf("Restore: %v", err)
	}
	for i, payload := range [][]byte{nil, []byte("not-a-grid-snapshot"), data[:len(data)/2]} {
		if err := fresh.Restore(payload); !errors.Is(err, impl.ErrSnapshot) {
			t.Fatalf("Restore(payload %d, %d bytes) = %v, want ErrSnapshot", i, len(payload), err)
		}
		if view, ok := fresh.Entity("e-1"); !ok || view.X != 1 || view.Y != 1 || view.Generation != 1 {
			t.Fatalf("Entity(e-1) after rejected payload %d = %+v/%v, want it unchanged", i, view, ok)
		}
		if view, ok := fresh.Observer("obs-1"); !ok || view.CX != 0 || view.CY != 0 {
			t.Fatalf("Observer(obs-1) after rejected payload %d = %+v/%v, want it unchanged", i, view, ok)
		}
	}
	if got := fresh.Stats().Restores; got != 1 {
		t.Fatalf("Stats().Restores = %d, want rejected payloads to leave it at 1", got)
	}
	if got := fresh.Generation(); got != 2 {
		t.Fatalf("Generation() = %d, want rejected payloads to leave it at 2", got)
	}
	spawnEntity(t, fresh, "e-2", 6, 6)
	if got := fresh.Generation(); got != 3 {
		t.Fatalf("Generation() after one more spawn = %d, want 3", got)
	}
	if err := fresh.Validate(); err != nil {
		t.Fatalf("Validate(): %v", err)
	}
}

func TestParallelSpawnsOnDistinctEntities(t *testing.T) {
	grid := newGrid(t)
	const workers = 4
	var wg sync.WaitGroup
	failures := make(chan error, workers)
	for i := 0; i < workers; i++ {
		wg.Add(1)
		go func(index int) {
			defer wg.Done()
			if _, err := grid.Spawn(fmt.Sprintf("e-%d", index), 1, 1); err != nil {
				failures <- err
			}
		}(i)
	}
	wg.Wait()
	close(failures)
	for err := range failures {
		t.Fatalf("Spawn: %v", err)
	}
	if got := grid.EntityCount(); got != workers {
		t.Fatalf("EntityCount() = %d, want %d", got, workers)
	}
	want := []string{"e-0", "e-1", "e-2", "e-3"}
	wantGridStrings(t, "Entities()", grid.Entities(), want)
	wantGridStrings(t, "CellEntities(0, 0)", grid.CellEntities(0, 0), want)
	if view, ok := grid.Cell(0, 0); !ok || view.Entities != workers {
		t.Fatalf("Cell(0, 0) = %+v/%v, want four entities", view, ok)
	}
	stats := grid.Stats()
	if stats.Spawns != workers || stats.Rejected != 0 || stats.Revision != 4 {
		t.Fatalf("Stats() = %+v, want four parallel spawns", stats)
	}
	if err := grid.Validate(); err != nil {
		t.Fatalf("Validate(): %v", err)
	}
}
