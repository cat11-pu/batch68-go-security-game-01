package task

import (
	"errors"
	"testing"

	impl "gsb/batch68-go-game-dev-08"
)

var supplyCfg = impl.SupplyConfig{
	BaseCap:              10,
	StartResources:       100,
	UnitPop:              2,
	UnitCost:             30,
	TrainFrames:          10,
	MaxOrdersPerBuilding: 2,
	MaxReserve:           6,
}

func mustSupply(t *testing.T, cfg impl.SupplyConfig) *impl.SupplyCapReservation {
	t.Helper()
	account, err := impl.NewSupplyCapReservation(cfg)
	if err != nil {
		t.Fatalf("NewSupplyCapReservation failed: %v", err)
	}
	if account == nil {
		t.Fatal("NewSupplyCapReservation returned nil")
	}
	return account
}

func mustEnqueue(t *testing.T, a *impl.SupplyCapReservation, orderID, building string) impl.OrderResult {
	t.Helper()
	result, err := a.Enqueue(orderID, building)
	if err != nil {
		t.Fatalf("Enqueue(%q, %q) failed: %v", orderID, building, err)
	}
	return result
}

func TestSupplyInitialAccount(t *testing.T) {
	a := mustSupply(t, supplyCfg)
	cfg := a.Config()
	if cfg.BaseCap != 10 || cfg.UnitPop != 2 || cfg.TrainFrames != 10 || cfg.MaxReserve != 6 {
		t.Fatalf("Config() = %+v, want the configured population and resource bounds", cfg)
	}
	state := a.State()
	if state.Cap != 10 || state.Used != 0 || state.Reserved != 0 || state.Free != 10 {
		t.Fatalf("initial cap/used/reserved/free = %d/%d/%d/%d, want 10/0/0/10",
			state.Cap, state.Used, state.Reserved, state.Free)
	}
	if state.Resources != 100 || state.OverCap || state.Orders != 0 || state.Units != 0 {
		t.Fatalf("initial account = %+v, want 100 resources and no orders", state)
	}
}

func TestSupplyCapSourceAddAndGeneration(t *testing.T) {
	a := mustSupply(t, supplyCfg)
	state, err := a.AddCapSource("barracks", 5, 1)
	if err != nil {
		t.Fatalf("AddCapSource failed: %v", err)
	}
	if state.Cap != 15 || state.Free != 15 {
		t.Fatalf("cap after source = %d free %d, want 15", state.Cap, state.Free)
	}
	state, err = a.AddCapSource("barracks", 8, 2)
	if err != nil {
		t.Fatalf("replacing source failed: %v", err)
	}
	if state.Cap != 18 {
		t.Fatalf("cap after replacement = %d, want 18", state.Cap)
	}
	if _, err := a.AddCapSource("barracks", 9, 2); !errors.Is(err, impl.ErrStaleGeneration) {
		t.Fatalf("same generation error = %v, want ErrStaleGeneration", err)
	}
	if _, err := a.AddCapSource("barracks", 9, 1); !errors.Is(err, impl.ErrStaleGeneration) {
		t.Fatalf("older generation error = %v, want ErrStaleGeneration", err)
	}
	if a.State().Cap != 18 {
		t.Fatalf("cap after rejected sources = %d, want 18", a.State().Cap)
	}
}

func TestSupplyCapSourceRemoval(t *testing.T) {
	a := mustSupply(t, supplyCfg)
	if _, err := a.AddCapSource("tower", 5, 2); err != nil {
		t.Fatalf("AddCapSource failed: %v", err)
	}
	if _, err := a.RemoveCapSource("tower", 1); !errors.Is(err, impl.ErrStaleGeneration) {
		t.Fatalf("stale removal error = %v, want ErrStaleGeneration", err)
	}
	state, err := a.RemoveCapSource("tower", 2)
	if err != nil {
		t.Fatalf("RemoveCapSource failed: %v", err)
	}
	if state.Cap != 10 {
		t.Fatalf("cap after removal = %d, want 10", state.Cap)
	}
	if _, err := a.RemoveCapSource("tower", 2); !errors.Is(err, impl.ErrNotFound) {
		t.Fatalf("second removal error = %v, want ErrNotFound", err)
	}
}

func TestSupplyEnqueueReservesPopAndResources(t *testing.T) {
	a := mustSupply(t, supplyCfg)
	result := mustEnqueue(t, a, "order-1", "barracks")
	if result.Remaining != 10 || result.Reserved != 2 || result.Resources != 70 {
		t.Fatalf("enqueue result = %+v, want remaining 10, reserved 2 and 70 resources", result)
	}
	state := a.State()
	if state.Reserved != 2 || state.Used != 0 || state.Free != 8 || state.Orders != 1 {
		t.Fatalf("state after enqueue = %+v, want 2 reserved, 8 free and one order", state)
	}
	orders := a.Orders()
	if len(orders) != 1 || orders[0].OrderID != "order-1" || orders[0].Remaining != 10 {
		t.Fatalf("orders = %+v, want the pending order at full frames", orders)
	}
	if a.Stats().Enqueued != 1 {
		t.Fatalf("enqueue counter = %d, want 1", a.Stats().Enqueued)
	}
}

func TestSupplyEnqueueRejectedWhenCapFull(t *testing.T) {
	cfg := supplyCfg
	cfg.BaseCap = 2
	a := mustSupply(t, cfg)
	mustEnqueue(t, a, "order-1", "barracks")
	before := a.State()
	if _, err := a.Enqueue("order-2", "barracks"); !errors.Is(err, impl.ErrCapExceeded) {
		t.Fatalf("full cap error = %v, want ErrCapExceeded", err)
	}
	after := a.State()
	if after.Resources != before.Resources || after.Reserved != before.Reserved || after.Orders != 1 {
		t.Fatalf("rejected order changed the account: before %+v after %+v", before, after)
	}
	if a.Stats().Rejected != 1 {
		t.Fatalf("rejected counter = %d, want 1", a.Stats().Rejected)
	}
}

func TestSupplyEnqueueRejectedWithoutResources(t *testing.T) {
	cfg := supplyCfg
	cfg.StartResources = 10
	a := mustSupply(t, cfg)
	if _, err := a.Enqueue("order-1", "barracks"); !errors.Is(err, impl.ErrNoResources) {
		t.Fatalf("poor enqueue error = %v, want ErrNoResources", err)
	}
	state := a.State()
	if state.Resources != 10 || state.Reserved != 0 || state.Orders != 0 {
		t.Fatalf("account after rejected order = %+v, want untouched resources", state)
	}
}

func TestSupplyAdvanceCompletesOrder(t *testing.T) {
	a := mustSupply(t, supplyCfg)
	mustEnqueue(t, a, "order-1", "barracks")
	report, err := a.Advance(10)
	if err != nil {
		t.Fatalf("Advance failed: %v", err)
	}
	if len(report.Completed) != 1 || report.Completed[0] != "order-1" {
		t.Fatalf("completed = %v, want order-1", report.Completed)
	}
	state := a.State()
	if state.Used != 2 || state.Reserved != 0 || state.Orders != 0 || state.Units != 1 {
		t.Fatalf("account after completion = %+v, want 2 used, 1 unit and no orders", state)
	}
	if state.Free != 8 || state.Resources != 70 {
		t.Fatalf("free/resources after completion = %d/%d, want 8/70", state.Free, state.Resources)
	}
	if a.Stats().Completed != 1 {
		t.Fatalf("completion counter = %d, want 1", a.Stats().Completed)
	}
}

func TestSupplyAdvanceKeepsRemainingFrames(t *testing.T) {
	a := mustSupply(t, supplyCfg)
	mustEnqueue(t, a, "order-1", "barracks")
	if _, err := a.Advance(4); err != nil {
		t.Fatalf("Advance failed: %v", err)
	}
	orders := a.Orders()
	if len(orders) != 1 || orders[0].Remaining != 6 {
		t.Fatalf("orders after 4 frames = %+v, want remaining 6", orders)
	}
	state := a.State()
	if state.Used != 0 || state.Reserved != 2 {
		t.Fatalf("account while training = %+v, want 2 reserved and no used population", state)
	}
}

func TestSupplyCancelRefundsUnfinishedShare(t *testing.T) {
	a := mustSupply(t, supplyCfg)
	mustEnqueue(t, a, "order-1", "barracks")
	if _, err := a.Advance(4); err != nil {
		t.Fatalf("Advance failed: %v", err)
	}
	refund, err := a.Cancel("order-1")
	if err != nil {
		t.Fatalf("Cancel failed: %v", err)
	}
	if refund.Amount != 18 || refund.Pop != 2 {
		t.Fatalf("refund = %+v, want 18 resources and 2 population", refund)
	}
	state := a.State()
	if state.Reserved != 0 || state.Resources != 88 || state.Orders != 0 {
		t.Fatalf("account after cancel = %+v, want 88 resources and no reservation", state)
	}
	if a.Stats().Cancelled != 1 {
		t.Fatalf("cancel counter = %d, want 1", a.Stats().Cancelled)
	}
}

func TestSupplyCancelUnknownOrder(t *testing.T) {
	a := mustSupply(t, supplyCfg)
	if _, err := a.Cancel("missing"); !errors.Is(err, impl.ErrNotFound) {
		t.Fatalf("unknown cancel error = %v, want ErrNotFound", err)
	}
}

func TestSupplyOverCapHaltsProductionUntilReleased(t *testing.T) {
	cfg := supplyCfg
	cfg.BaseCap = 4
	cfg.StartResources = 300
	a := mustSupply(t, cfg)
	if _, err := a.AddCapSource("camp", 4, 1); err != nil {
		t.Fatalf("AddCapSource failed: %v", err)
	}
	mustEnqueue(t, a, "order-1", "b1")
	mustEnqueue(t, a, "order-2", "b2")
	mustEnqueue(t, a, "order-3", "b3")
	if _, err := a.Advance(20); err != nil {
		t.Fatalf("Advance failed: %v", err)
	}
	if state := a.State(); state.Used != 6 || state.OverCap {
		t.Fatalf("account after three units = %+v, want 6 used and within cap", state)
	}
	mustEnqueue(t, a, "order-4", "b4")
	if _, err := a.RemoveCapSource("camp", 1); err != nil {
		t.Fatalf("RemoveCapSource failed: %v", err)
	}
	state := a.State()
	if !state.OverCap || state.Used != 6 || state.Cap != 4 {
		t.Fatalf("over-cap state = %+v, want 6 used above cap 4", state)
	}
	if _, err := a.Enqueue("order-5", "b5"); !errors.Is(err, impl.ErrOverCap) {
		t.Fatalf("enqueue while over cap error = %v, want ErrOverCap", err)
	}
	report, err := a.Advance(3)
	if err != nil {
		t.Fatalf("Advance while over cap failed: %v", err)
	}
	if !report.OverCap || len(report.Halted) != 1 || report.Halted[0] != "order-4" {
		t.Fatalf("over-cap advance = %+v, want order-4 halted", report)
	}
	if a.Orders()[0].Remaining != 10 {
		t.Fatalf("halted order remaining = %d, want 10 frozen frames", a.Orders()[0].Remaining)
	}
	if _, err := a.ReleaseUnits(4); err != nil {
		t.Fatalf("ReleaseUnits failed: %v", err)
	}
	if a.State().OverCap || a.State().Used != 2 {
		t.Fatalf("state after releasing units = %+v, want 2 used and back within cap", a.State())
	}
	if _, err := a.Advance(2); err != nil {
		t.Fatalf("Advance after recovery failed: %v", err)
	}
	if a.Orders()[0].Remaining != 8 {
		t.Fatalf("resumed order remaining = %d, want 8", a.Orders()[0].Remaining)
	}
}

func TestSupplyReleaseUnitsDoesNotFreeReservations(t *testing.T) {
	a := mustSupply(t, supplyCfg)
	mustEnqueue(t, a, "order-1", "barracks")
	if _, err := a.Advance(10); err != nil {
		t.Fatalf("Advance failed: %v", err)
	}
	mustEnqueue(t, a, "order-2", "barracks")
	if _, err := a.ReleaseUnits(1); err != nil {
		t.Fatalf("ReleaseUnits failed: %v", err)
	}
	state := a.State()
	if state.Used != 1 || state.Reserved != 2 || state.Free != 7 {
		t.Fatalf("state after release = %+v, want used 1, reserved 2 and free 7", state)
	}
	if a.Stats().Released != 1 {
		t.Fatalf("release counter = %d, want 1", a.Stats().Released)
	}
}

func TestSupplyQueueAndReserveBounds(t *testing.T) {
	cfg := supplyCfg
	cfg.MaxReserve = 4
	a := mustSupply(t, cfg)
	mustEnqueue(t, a, "order-1", "b1")
	mustEnqueue(t, a, "order-2", "b1")
	if _, err := a.Enqueue("order-3", "b1"); !errors.Is(err, impl.ErrQueueFull) {
		t.Fatalf("third order error = %v, want ErrQueueFull", err)
	}
	if _, err := a.Enqueue("order-4", "b2"); !errors.Is(err, impl.ErrReserveExceeded) {
		t.Fatalf("reserve overflow error = %v, want ErrReserveExceeded", err)
	}
	if a.State().Reserved != 4 || a.State().Orders != 2 {
		t.Fatalf("account after rejected orders = %+v, want 4 reserved and 2 orders", a.State())
	}
}

func TestSupplySnapshotRecomputesCapFromSources(t *testing.T) {
	a := mustSupply(t, supplyCfg)
	if _, err := a.AddCapSource("barracks", 5, 1); err != nil {
		t.Fatalf("AddCapSource failed: %v", err)
	}
	mustEnqueue(t, a, "order-1", "barracks")
	if _, err := a.Advance(3); err != nil {
		t.Fatalf("Advance failed: %v", err)
	}
	data, err := a.Snapshot()
	if err != nil || len(data) == 0 {
		t.Fatalf("Snapshot = %d bytes/%v, want data", len(data), err)
	}
	cfg := supplyCfg
	cfg.BaseCap = 20
	restored := mustSupply(t, cfg)
	if err := restored.Restore(data); err != nil {
		t.Fatalf("Restore failed: %v", err)
	}
	state := restored.State()
	if state.Cap != 25 || state.Reserved != 2 || state.Free != 23 {
		t.Fatalf("restored account = %+v, want cap 25 recomputed with the local base and 2 reserved", state)
	}
	orders := restored.Orders()
	if len(orders) != 1 || orders[0].Remaining != 7 || orders[0].Halted {
		t.Fatalf("restored orders = %+v, want one active order with 7 frames left", orders)
	}
	if _, err := restored.Advance(7); err != nil {
		t.Fatalf("Advance after restore failed: %v", err)
	}
	if restored.State().Used != 2 || restored.State().Units != 1 {
		t.Fatalf("account after restored training = %+v, want one completed unit", restored.State())
	}
}

func TestSupplyRestoreRejectsMalformedSnapshot(t *testing.T) {
	a := mustSupply(t, supplyCfg)
	mustEnqueue(t, a, "order-1", "barracks")
	if err := a.Restore(nil); !errors.Is(err, impl.ErrBadSnapshot) {
		t.Fatalf("nil restore error = %v, want ErrBadSnapshot", err)
	}
	if err := a.Restore([]byte("{not-a-supply-snapshot")); !errors.Is(err, impl.ErrBadSnapshot) {
		t.Fatalf("malformed restore error = %v, want ErrBadSnapshot", err)
	}
	if a.State().Reserved != 2 || a.State().Orders != 1 {
		t.Fatalf("account after bad restore = %+v, want the original reservation", a.State())
	}
}
