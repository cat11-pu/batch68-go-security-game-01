package task

import (
	"errors"
	"testing"

	impl "gsb/batch68-go-game-dev-09"
)

var prodCfg = impl.ProdConfig{
	MaxQueueLen:              3,
	TailRefundPercent:        100,
	HeadRefundPenaltyPercent: 25,
	MaxBuildings:             4,
}

func mustProd(t *testing.T, cfg impl.ProdConfig) *impl.ProductionQueueRally {
	t.Helper()
	p, err := impl.NewProductionQueueRally(cfg)
	if err != nil {
		t.Fatalf("NewProductionQueueRally failed: %v", err)
	}
	if p == nil {
		t.Fatal("NewProductionQueueRally returned nil")
	}
	return p
}

func mustAddBuilding(t *testing.T, p *impl.ProductionQueueRally, id, owner string, x, y int) impl.BuildingState {
	t.Helper()
	state, err := p.AddBuilding(id, owner, x, y)
	if err != nil {
		t.Fatalf("AddBuilding(%q) failed: %v", id, err)
	}
	return state
}

func mustProdEnqueue(t *testing.T, p *impl.ProductionQueueRally, building string, spec impl.OrderSpec) impl.QueueResult {
	t.Helper()
	result, err := p.Enqueue(building, spec)
	if err != nil {
		t.Fatalf("Enqueue(%q) failed: %v", spec.OrderID, err)
	}
	return result
}

func mustAdvance(t *testing.T, p *impl.ProductionQueueRally, ticks int) impl.AdvanceReport {
	t.Helper()
	report, err := p.Advance(ticks)
	if err != nil {
		t.Fatalf("Advance(%d) failed: %v", ticks, err)
	}
	return report
}

func TestProductionInitialConfigAndBounds(t *testing.T) {
	p := mustProd(t, prodCfg)
	cfg := p.Config()
	if cfg.MaxQueueLen != 3 || cfg.TailRefundPercent != 100 || cfg.MaxBuildings != 4 {
		t.Fatalf("Config() = %+v, want the configured queue and refund bounds", cfg)
	}
	state := p.State()
	if state.Frame != 0 || state.Buildings != 0 || state.Queued != 0 || state.Units != 0 || state.Pending != 0 {
		t.Fatalf("initial state = %+v, want an empty picture", state)
	}
	if _, err := impl.NewProductionQueueRally(impl.ProdConfig{MaxQueueLen: 0, TailRefundPercent: 100, MaxBuildings: 1}); !errors.Is(err, impl.ErrInvalidConfig) {
		t.Fatalf("zero queue error = %v, want ErrInvalidConfig", err)
	}
	if _, err := impl.NewProductionQueueRally(impl.ProdConfig{MaxQueueLen: 2, TailRefundPercent: 120, MaxBuildings: 1}); !errors.Is(err, impl.ErrInvalidConfig) {
		t.Fatalf("bad refund error = %v, want ErrInvalidConfig", err)
	}
	if _, err := impl.NewProductionQueueRally(impl.ProdConfig{MaxQueueLen: 2, TailRefundPercent: 100, HeadRefundPenaltyPercent: 150, MaxBuildings: 1}); !errors.Is(err, impl.ErrInvalidConfig) {
		t.Fatalf("bad penalty error = %v, want ErrInvalidConfig", err)
	}
}

func TestProductionAddBuilding(t *testing.T) {
	p := mustProd(t, prodCfg)
	state := mustAddBuilding(t, p, "b1", "player", 10, 20)
	if state.ID != "b1" || state.Owner != "player" || state.X != 10 || state.Y != 20 || state.QueueLen != 0 {
		t.Fatalf("building state = %+v, want b1 owned by player at 10,20", state)
	}
	if p.State().Buildings != 1 {
		t.Fatalf("building count = %d, want 1", p.State().Buildings)
	}
	if _, err := p.AddBuilding("b1", "player", 0, 0); !errors.Is(err, impl.ErrBuildingExists) {
		t.Fatalf("duplicate building error = %v, want ErrBuildingExists", err)
	}
	if _, err := p.AddBuilding("", "player", 0, 0); !errors.Is(err, impl.ErrInvalidRequest) {
		t.Fatalf("empty id error = %v, want ErrInvalidRequest", err)
	}
	if _, err := p.AddBuilding("b2", "", 0, 0); !errors.Is(err, impl.ErrInvalidRequest) {
		t.Fatalf("empty owner error = %v, want ErrInvalidRequest", err)
	}
	mustAddBuilding(t, p, "b2", "player", 1, 1)
	mustAddBuilding(t, p, "b3", "player", 2, 2)
	mustAddBuilding(t, p, "b4", "player", 3, 3)
	if _, err := p.AddBuilding("b5", "player", 4, 4); !errors.Is(err, impl.ErrTooManyBuildings) {
		t.Fatalf("building budget error = %v, want ErrTooManyBuildings", err)
	}
}

func TestProductionEnqueueAppendsOrder(t *testing.T) {
	p := mustProd(t, prodCfg)
	mustAddBuilding(t, p, "b1", "player", 0, 0)
	result := mustProdEnqueue(t, p, "b1", impl.OrderSpec{OrderID: "o1", UnitType: "swordsman", Frames: 10, Cost: 100})
	if result.Remaining != 10 || result.QueueLen != 1 || result.Paused {
		t.Fatalf("enqueue result = %+v, want 10 frames at the head of one order", result)
	}
	orders := p.Orders("b1")
	if len(orders) != 1 || orders[0].OrderID != "o1" || orders[0].UnitType != "swordsman" || orders[0].Remaining != 10 {
		t.Fatalf("orders = %+v, want the accepted order", orders)
	}
	if _, err := p.Enqueue("b1", impl.OrderSpec{OrderID: "o1", UnitType: "archer", Frames: 5, Cost: 10}); !errors.Is(err, impl.ErrDuplicateOrder) {
		t.Fatalf("duplicate order error = %v, want ErrDuplicateOrder", err)
	}
	mustProdEnqueue(t, p, "b1", impl.OrderSpec{OrderID: "o2", UnitType: "archer", Frames: 5, Cost: 10})
	mustProdEnqueue(t, p, "b1", impl.OrderSpec{OrderID: "o3", UnitType: "archer", Frames: 3, Cost: 10})
	if _, err := p.Enqueue("b1", impl.OrderSpec{OrderID: "o4", UnitType: "archer", Frames: 3, Cost: 10}); !errors.Is(err, impl.ErrQueueFull) {
		t.Fatalf("queue overflow error = %v, want ErrQueueFull", err)
	}
	if p.State().Queued != 3 || p.Stats().Enqueued != 3 {
		t.Fatalf("queued/enqueued = %d/%d, want 3/3", p.State().Queued, p.Stats().Enqueued)
	}
}

func TestProductionAdvanceOnlyHeadProgresses(t *testing.T) {
	p := mustProd(t, prodCfg)
	mustAddBuilding(t, p, "b1", "player", 0, 0)
	mustProdEnqueue(t, p, "b1", impl.OrderSpec{OrderID: "o1", UnitType: "swordsman", Frames: 5, Cost: 10})
	mustProdEnqueue(t, p, "b1", impl.OrderSpec{OrderID: "o2", UnitType: "archer", Frames: 7, Cost: 10})
	report := mustAdvance(t, p, 2)
	if len(report.Completed) != 0 || len(p.Units()) != 0 {
		t.Fatalf("advance report = %+v, want no completion after two frames", report)
	}
	orders := p.Orders("b1")
	if len(orders) != 2 || orders[0].Remaining != 3 || orders[1].Remaining != 7 {
		t.Fatalf("orders after two frames = %+v, want head 3 and tail 7", orders)
	}
}

func TestProductionMissingTechPausesHead(t *testing.T) {
	p := mustProd(t, prodCfg)
	mustAddBuilding(t, p, "b1", "player", 0, 0)
	mustProdEnqueue(t, p, "b1", impl.OrderSpec{OrderID: "o1", UnitType: "rider", Frames: 10, Cost: 10, PrereqTech: "riding"})
	report := mustAdvance(t, p, 3)
	orders := p.Orders("b1")
	if len(orders) != 1 || orders[0].Remaining != 10 || !orders[0].Paused || orders[0].Reason == "" {
		t.Fatalf("paused order = %+v, want full frames and a pause reason", orders)
	}
	if len(report.Paused) != 1 || report.Paused[0] != "o1" {
		t.Fatalf("paused report = %v, want o1", report.Paused)
	}
	if p.Stats().PausedFrames != 3 {
		t.Fatalf("paused frame counter = %d, want 3", p.Stats().PausedFrames)
	}
}

func TestProductionTechResumeKeepsRemainingFrames(t *testing.T) {
	p := mustProd(t, prodCfg)
	mustAddBuilding(t, p, "b1", "player", 0, 0)
	mustProdEnqueue(t, p, "b1", impl.OrderSpec{OrderID: "o1", UnitType: "rider", Frames: 10, Cost: 10, PrereqTech: "riding"})
	mustAdvance(t, p, 4)
	tech, err := p.SetPrereqTech("riding", true)
	if err != nil {
		t.Fatalf("SetPrereqTech failed: %v", err)
	}
	if !tech.Ready || tech.Affected != 1 {
		t.Fatalf("tech report = %+v, want one affected order", tech)
	}
	mustAdvance(t, p, 3)
	orders := p.Orders("b1")
	if len(orders) != 1 || orders[0].Remaining != 7 || orders[0].Paused {
		t.Fatalf("resumed order = %+v, want remaining 7 without a reset", orders)
	}
}

func TestProductionMissingBuildingPrereqPausesHead(t *testing.T) {
	p := mustProd(t, prodCfg)
	mustAddBuilding(t, p, "b1", "player", 0, 0)
	mustProdEnqueue(t, p, "b1", impl.OrderSpec{OrderID: "o1", UnitType: "knight", Frames: 10, Cost: 10, PrereqBuilding: "forge"})
	mustAdvance(t, p, 2)
	if orders := p.Orders("b1"); orders[0].Remaining != 10 || !orders[0].Paused {
		t.Fatalf("order before forge = %+v, want a paused full-frames order", orders)
	}
	mustAddBuilding(t, p, "forge", "player", 5, 5)
	mustAdvance(t, p, 2)
	if orders := p.Orders("b1"); orders[0].Remaining != 8 || orders[0].Paused {
		t.Fatalf("order after forge = %+v, want remaining 8 and resumed", orders)
	}
}

func TestProductionTailCancelRefundsFully(t *testing.T) {
	p := mustProd(t, prodCfg)
	mustAddBuilding(t, p, "b1", "player", 0, 0)
	mustProdEnqueue(t, p, "b1", impl.OrderSpec{OrderID: "o1", UnitType: "swordsman", Frames: 10, Cost: 100})
	mustProdEnqueue(t, p, "b1", impl.OrderSpec{OrderID: "o2", UnitType: "archer", Frames: 5, Cost: 50})
	mustAdvance(t, p, 2)
	report, err := p.CancelOrder("b1", "o2")
	if err != nil {
		t.Fatalf("CancelOrder failed: %v", err)
	}
	if report.Amount != 50 || report.Head {
		t.Fatalf("tail cancel = %+v, want 50 refunded and not a head cancel", report)
	}
	orders := p.Orders("b1")
	if len(orders) != 1 || orders[0].OrderID != "o1" || orders[0].Remaining != 8 {
		t.Fatalf("queue after tail cancel = %+v, want o1 untouched at 8 frames", orders)
	}
}

func TestProductionHeadCancelAppliesPenalty(t *testing.T) {
	p := mustProd(t, prodCfg)
	mustAddBuilding(t, p, "b1", "player", 0, 0)
	mustProdEnqueue(t, p, "b1", impl.OrderSpec{OrderID: "o1", UnitType: "swordsman", Frames: 10, Cost: 100})
	mustAdvance(t, p, 4)
	report, err := p.CancelOrder("b1", "o1")
	if err != nil {
		t.Fatalf("CancelOrder failed: %v", err)
	}
	if report.Amount != 45 || !report.Head {
		t.Fatalf("head cancel = %+v, want 45 refunded from 6 unfinished frames", report)
	}
	if len(p.Orders("b1")) != 0 || p.Stats().Cancelled != 1 {
		t.Fatalf("queue after head cancel = %v, want empty", p.Orders("b1"))
	}
}

func TestProductionMiddleCancelRejected(t *testing.T) {
	p := mustProd(t, prodCfg)
	mustAddBuilding(t, p, "b1", "player", 0, 0)
	mustProdEnqueue(t, p, "b1", impl.OrderSpec{OrderID: "o1", UnitType: "swordsman", Frames: 10, Cost: 100})
	mustProdEnqueue(t, p, "b1", impl.OrderSpec{OrderID: "o2", UnitType: "archer", Frames: 10, Cost: 60})
	mustProdEnqueue(t, p, "b1", impl.OrderSpec{OrderID: "o3", UnitType: "archer", Frames: 10, Cost: 30})
	if _, err := p.CancelOrder("b1", "o2"); !errors.Is(err, impl.ErrNotTail) {
		t.Fatalf("middle cancel error = %v, want ErrNotTail", err)
	}
	report, err := p.CancelOrder("b1", "o3")
	if err != nil {
		t.Fatalf("tail cancel failed: %v", err)
	}
	if report.Amount != 30 || report.Head {
		t.Fatalf("tail cancel = %+v, want 30 refunded", report)
	}
	if len(p.Orders("b1")) != 2 {
		t.Fatalf("queue length after tail cancel = %d, want 2", len(p.Orders("b1")))
	}
}

func TestProductionCompletionSpawnsAtRally(t *testing.T) {
	p := mustProd(t, prodCfg)
	mustAddBuilding(t, p, "b1", "player", 10, 20)
	if _, err := p.SetRally("knight", impl.RallyPoint{X: 50, Y: 60, Valid: true, Reachable: true}); err != nil {
		t.Fatalf("SetRally failed: %v", err)
	}
	mustProdEnqueue(t, p, "b1", impl.OrderSpec{OrderID: "o1", UnitType: "knight", Frames: 3, Cost: 10})
	report := mustAdvance(t, p, 3)
	if len(report.Completed) != 1 || report.Completed[0] != "o1" {
		t.Fatalf("completed = %v, want o1", report.Completed)
	}
	if p.State().Pending != 1 || len(p.Units()) != 0 {
		t.Fatalf("pending/units after completion = %d/%d, want one pending unit", p.State().Pending, len(p.Units()))
	}
	spawnReport := mustAdvance(t, p, 1)
	if len(spawnReport.Spawned) != 1 || len(p.Units()) != 1 {
		t.Fatalf("spawn report = %+v, want one spawned unit", spawnReport)
	}
	unit := p.Units()[0]
	if unit.UnitType != "knight" || unit.Owner != "player" || !unit.HasDest || unit.Held {
		t.Fatalf("spawned unit = %+v, want an owned knight moving to the rally", unit)
	}
	if unit.DestX != 50 || unit.DestY != 60 || unit.X != 50 || unit.Y != 60 {
		t.Fatalf("unit destination = %+v, want 50,60", unit)
	}
	if p.Stats().Completed != 1 || p.Stats().Spawned != 1 {
		t.Fatalf("stats = %+v, want one completion and one spawn", p.Stats())
	}
}

func TestProductionUnreachableRallyHoldsUnit(t *testing.T) {
	p := mustProd(t, prodCfg)
	mustAddBuilding(t, p, "b1", "player", 10, 20)
	if _, err := p.SetRally("knight", impl.RallyPoint{X: 50, Y: 60, Valid: true, Reachable: false}); err != nil {
		t.Fatalf("SetRally failed: %v", err)
	}
	mustProdEnqueue(t, p, "b1", impl.OrderSpec{OrderID: "o1", UnitType: "knight", Frames: 2, Cost: 10})
	mustAdvance(t, p, 2)
	mustAdvance(t, p, 1)
	units := p.Units()
	if len(units) != 1 {
		t.Fatalf("units = %d, want 1", len(units))
	}
	unit := units[0]
	if !unit.Held || unit.HasDest || unit.X != 10 || unit.Y != 20 {
		t.Fatalf("held unit = %+v, want it standing at the building", unit)
	}
}

func TestProductionDestroyConvertsPendingAndRefundsQueue(t *testing.T) {
	p := mustProd(t, prodCfg)
	mustAddBuilding(t, p, "b1", "player", 10, 20)
	mustProdEnqueue(t, p, "b1", impl.OrderSpec{OrderID: "o1", UnitType: "knight", Frames: 2, Cost: 40})
	mustProdEnqueue(t, p, "b1", impl.OrderSpec{OrderID: "o2", UnitType: "archer", Frames: 10, Cost: 100})
	mustAdvance(t, p, 2)
	report, err := p.DestroyBuilding("b1")
	if err != nil {
		t.Fatalf("DestroyBuilding failed: %v", err)
	}
	if len(report.Cancelled) != 1 || report.Cancelled[0] != "o2" || report.Refund != 100 {
		t.Fatalf("destroy report = %+v, want o2 cancelled with 100 refunded", report)
	}
	if len(report.Spawned) != 1 || len(p.Units()) != 1 {
		t.Fatalf("destroy spawn = %d/%d, want the pending unit converted", len(report.Spawned), len(p.Units()))
	}
	unit := p.Units()[0]
	if unit.UnitType != "knight" || unit.Owner != "player" || !unit.Held {
		t.Fatalf("converted unit = %+v, want an owned knight held at the lost building", unit)
	}
	if p.State().Buildings != 0 || p.State().Queued != 0 || p.State().Pending != 0 {
		t.Fatalf("state after destroy = %+v, want the building and queue removed", p.State())
	}
	if p.Stats().Destroyed != 1 {
		t.Fatalf("destroy counter = %d, want 1", p.Stats().Destroyed)
	}
}

func TestProductionSnapshotKeepsPauseAndOrder(t *testing.T) {
	p := mustProd(t, prodCfg)
	mustAddBuilding(t, p, "b1", "player", 0, 0)
	mustProdEnqueue(t, p, "b1", impl.OrderSpec{OrderID: "o1", UnitType: "rider", Frames: 10, Cost: 10, PrereqTech: "riding"})
	mustProdEnqueue(t, p, "b1", impl.OrderSpec{OrderID: "o2", UnitType: "archer", Frames: 5, Cost: 10})
	mustAdvance(t, p, 3)
	data, err := p.Snapshot()
	if err != nil || len(data) == 0 {
		t.Fatalf("Snapshot = %d bytes/%v, want data", len(data), err)
	}
	restored := mustProd(t, prodCfg)
	if err := restored.Restore(data); err != nil {
		t.Fatalf("Restore failed: %v", err)
	}
	if restored.State().Frame != 3 || restored.State().Buildings != 1 || restored.State().Queued != 2 {
		t.Fatalf("restored state = %+v, want frame 3 with two orders", restored.State())
	}
	orders := restored.Orders("b1")
	if len(orders) != 2 || orders[0].OrderID != "o1" || orders[0].Remaining != 10 || !orders[0].Paused {
		t.Fatalf("restored orders = %+v, want o1 paused at full frames", orders)
	}
	mustAdvance(t, restored, 2)
	if orders := restored.Orders("b1"); orders[0].Remaining != 10 {
		t.Fatalf("paused order after restore = %d, want 10 frozen frames", orders[0].Remaining)
	}
	if _, err := restored.SetPrereqTech("riding", true); err != nil {
		t.Fatalf("SetPrereqTech failed: %v", err)
	}
	mustAdvance(t, restored, 2)
	if orders := restored.Orders("b1"); orders[0].Remaining != 8 {
		t.Fatalf("resumed order after restore = %d, want 8", orders[0].Remaining)
	}
}

func TestProductionRestoreRejectsMalformedSnapshot(t *testing.T) {
	p := mustProd(t, prodCfg)
	mustAddBuilding(t, p, "b1", "player", 0, 0)
	mustProdEnqueue(t, p, "b1", impl.OrderSpec{OrderID: "o1", UnitType: "swordsman", Frames: 4, Cost: 10})
	if err := p.Restore(nil); !errors.Is(err, impl.ErrBadSnapshot) {
		t.Fatalf("nil restore error = %v, want ErrBadSnapshot", err)
	}
	if err := p.Restore([]byte("{not-a-production-snapshot")); !errors.Is(err, impl.ErrBadSnapshot) {
		t.Fatalf("malformed restore error = %v, want ErrBadSnapshot", err)
	}
	if p.State().Buildings != 1 || len(p.Orders("b1")) != 1 {
		t.Fatalf("state after bad restore = %+v, want the original building and order", p.State())
	}
}
