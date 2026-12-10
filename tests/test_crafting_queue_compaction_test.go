package task

import (
	"errors"
	"fmt"
	"reflect"
	"sync"
	"testing"

	impl "gsb/batch68-go-game-crafting-queue-compaction"
)

func craftTestConfig() impl.Config {
	return impl.Config{
		MaxTracked:     16,
		MaterialBudget: 10,
		PriorityLevels: 3,
		CompactBatch:   2,
	}
}

func craftSpec(orderID, recipeID string, priority int, lines ...impl.MaterialLine) impl.CraftSpec {
	return impl.CraftSpec{
		OrderID:   orderID,
		RecipeID:  recipeID,
		Priority:  priority,
		Materials: lines,
	}
}

func mustEnqueueCraft(t *testing.T, ledger *impl.CraftQueueLedger, spec impl.CraftSpec) impl.OrderStamp {
	t.Helper()
	stamp, err := ledger.Enqueue(spec)
	if err != nil {
		t.Fatalf("Enqueue(%q) failed: %v", spec.OrderID, err)
	}
	return stamp
}

func mustCompleteCraft(t *testing.T, ledger *impl.CraftQueueLedger, orderID string) impl.Completion {
	t.Helper()
	completion, err := ledger.Complete(orderID)
	if err != nil {
		t.Fatalf("Complete(%q) failed: %v", orderID, err)
	}
	return completion
}

func TestCraftConfigDefaultsAndInitialClock(t *testing.T) {
	ledger := impl.NewCraftQueueLedger(impl.Config{})
	want := impl.Config{
		MaxTracked:     impl.DefaultMaxTracked,
		MaterialBudget: impl.DefaultMaterialBudget,
		PriorityLevels: impl.DefaultPriorityLevels,
		CompactBatch:   impl.DefaultCompactBatch,
	}
	if got := ledger.Config(); got != want {
		t.Fatalf("Config() = %+v, want %+v", got, want)
	}
	if got := ledger.Clock(); got != 0 {
		t.Fatalf("Clock() = %d, want 0 for a fresh ledger", got)
	}
	if got := ledger.Generation(); got != 1 {
		t.Fatalf("Generation() = %d, want 1 for a fresh ledger", got)
	}
	if err := ledger.Configure(craftTestConfig()); err != nil {
		t.Fatalf("Configure() = %v, want nil", err)
	}
}

func TestCraftConfigureRejectsInvalidBounds(t *testing.T) {
	ledger := impl.NewCraftQueueLedger(craftTestConfig())
	bad := craftTestConfig()
	bad.MaxTracked = 0
	if err := ledger.Configure(bad); !errors.Is(err, impl.ErrBadConfig) {
		t.Fatalf("Configure(zero tracked) = %v, want %v", err, impl.ErrBadConfig)
	}
	bad = craftTestConfig()
	bad.PriorityLevels = impl.MaxPriorityLevels + 1
	if err := ledger.Configure(bad); !errors.Is(err, impl.ErrBadConfig) {
		t.Fatalf("Configure(too many levels) = %v, want %v", err, impl.ErrBadConfig)
	}
}

func TestCraftConstructorClipsOutsideBounds(t *testing.T) {
	ledger := impl.NewCraftQueueLedger(impl.Config{
		MaxTracked:     impl.MaxTrackedOrders + 1,
		MaterialBudget: impl.MaxMaterialBudget + 1,
		PriorityLevels: impl.MaxPriorityLevels + 1,
		CompactBatch:   impl.MaxCompactBatch + 1,
	})
	want := impl.Config{
		MaxTracked:     impl.MaxTrackedOrders,
		MaterialBudget: impl.MaxMaterialBudget,
		PriorityLevels: impl.MaxPriorityLevels,
		CompactBatch:   impl.MaxCompactBatch,
	}
	if got := ledger.Config(); got != want {
		t.Fatalf("Config() = %+v, want clipped %+v", got, want)
	}
	stamp, err := ledger.Enqueue(craftSpec("order-1", "potion", 0, impl.MaterialLine{MaterialID: "herb", Quantity: 1}))
	if err != nil {
		t.Fatalf("Enqueue() failed: %v", err)
	}
	if stamp.Sequence != 1 || stamp.State != impl.OrderPending {
		t.Fatalf("stamp = %+v, want the first pending order", stamp)
	}
}

func TestCraftEnqueueReservesMaterials(t *testing.T) {
	ledger := impl.NewCraftQueueLedger(craftTestConfig())
	stamp := mustEnqueueCraft(t, ledger, craftSpec("order-1", "potion", 1,
		impl.MaterialLine{MaterialID: "herb", Quantity: 3},
		impl.MaterialLine{MaterialID: "water", Quantity: 2},
	))
	want := impl.OrderStamp{
		OrderID:    "order-1",
		RecipeID:   "potion",
		Priority:   1,
		Sequence:   1,
		State:      impl.OrderPending,
		EnqueuedAt: 0,
		SettledAt:  0,
	}
	if stamp != want {
		t.Fatalf("Enqueue() = %+v, want %+v", stamp, want)
	}
	herb, err := ledger.ReservedOf("herb")
	if err != nil {
		t.Fatalf("ReservedOf(herb) failed: %v", err)
	}
	wantHerb := impl.MaterialStamp{MaterialID: "herb", Budget: 10, Reserved: 3, Available: 7, Orders: 1}
	if herb != wantHerb {
		t.Fatalf("ReservedOf(herb) = %+v, want %+v", herb, wantHerb)
	}
	lines, err := ledger.MaterialsOf("order-1")
	if err != nil {
		t.Fatalf("MaterialsOf() failed: %v", err)
	}
	wantLines := []impl.MaterialLine{
		{MaterialID: "herb", Quantity: 3},
		{MaterialID: "water", Quantity: 2},
	}
	if !reflect.DeepEqual(lines, wantLines) {
		t.Fatalf("MaterialsOf() = %+v, want %+v", lines, wantLines)
	}
	position, err := ledger.Position("order-1")
	if err != nil || position != 1 {
		t.Fatalf("Position() = %d/%v, want 1", position, err)
	}
	queue, err := ledger.PeekQueue(10)
	if err != nil {
		t.Fatalf("PeekQueue() failed: %v", err)
	}
	wantQueue := []impl.QueueEntry{{OrderID: "order-1", RecipeID: "potion", Priority: 1, Sequence: 1, Position: 1}}
	if !reflect.DeepEqual(queue, wantQueue) {
		t.Fatalf("PeekQueue() = %+v, want %+v", queue, wantQueue)
	}
	stats := ledger.Stats()
	if stats.Enqueued != 1 || stats.Tracked != 1 || stats.Pending != 1 || stats.ReservedOrders != 1 || stats.Clock != 0 || stats.Generation != 1 {
		t.Fatalf("stats = %+v, want one pending reserved order", stats)
	}
}

func TestCraftEnqueueBatchReservesInOrder(t *testing.T) {
	ledger := impl.NewCraftQueueLedger(craftTestConfig())
	batch, err := ledger.EnqueueBatch([]impl.CraftSpec{
		craftSpec("order-1", "potion", 1, impl.MaterialLine{MaterialID: "herb", Quantity: 1}),
		craftSpec("order-2", "scroll", 0, impl.MaterialLine{MaterialID: "water", Quantity: 1}),
		craftSpec("order-3", "tonic", 1, impl.MaterialLine{MaterialID: "herb", Quantity: 1}),
	})
	if err != nil {
		t.Fatalf("EnqueueBatch() failed: %v", err)
	}
	if batch.Enqueued != 3 || batch.Generation != 1 {
		t.Fatalf("EnqueueBatch() = %+v, want three enqueues in generation 1", batch)
	}
	queue, err := ledger.PeekQueue(10)
	if err != nil {
		t.Fatalf("PeekQueue() failed: %v", err)
	}
	want := []impl.QueueEntry{
		{OrderID: "order-2", RecipeID: "scroll", Priority: 0, Sequence: 2, Position: 1},
		{OrderID: "order-1", RecipeID: "potion", Priority: 1, Sequence: 1, Position: 2},
		{OrderID: "order-3", RecipeID: "tonic", Priority: 1, Sequence: 3, Position: 3},
	}
	if !reflect.DeepEqual(queue, want) {
		t.Fatalf("PeekQueue() = %+v, want %+v", queue, want)
	}
	position, err := ledger.Position("order-1")
	if err != nil || position != 2 {
		t.Fatalf("Position(order-1) = %d/%v, want 2", position, err)
	}
	duplicate, err := ledger.EnqueueBatch([]impl.CraftSpec{
		craftSpec("order-4", "potion", 0, impl.MaterialLine{MaterialID: "herb", Quantity: 1}),
		craftSpec("order-4", "potion", 0, impl.MaterialLine{MaterialID: "herb", Quantity: 1}),
	})
	if !errors.Is(err, impl.ErrDuplicateInBatch) {
		t.Fatalf("EnqueueBatch(duplicate) = %v, want %v", err, impl.ErrDuplicateInBatch)
	}
	if duplicate.Enqueued != 0 {
		t.Fatalf("EnqueueBatch(duplicate) = %+v, want nothing enqueued", duplicate)
	}
	if count := ledger.TrackedCount(); count != 3 {
		t.Fatalf("TrackedCount() = %d, want the rejected batch to leave three orders", count)
	}
}

func TestCraftCompleteConsumesReservation(t *testing.T) {
	ledger := impl.NewCraftQueueLedger(craftTestConfig())
	mustEnqueueCraft(t, ledger, craftSpec("order-1", "potion", 1,
		impl.MaterialLine{MaterialID: "herb", Quantity: 3},
		impl.MaterialLine{MaterialID: "water", Quantity: 2},
	))

	completion := mustCompleteCraft(t, ledger, "order-1")
	want := impl.Completion{
		OrderID:    "order-1",
		RecipeID:   "potion",
		Output:     1,
		Consumed:   []impl.MaterialLine{{MaterialID: "herb", Quantity: 3}, {MaterialID: "water", Quantity: 2}},
		Clock:      0,
		Order:      1,
		Generation: 1,
	}
	if !reflect.DeepEqual(completion, want) {
		t.Fatalf("Complete() = %+v, want %+v", completion, want)
	}
	status, err := ledger.Status("order-1")
	if err != nil {
		t.Fatalf("Status() failed: %v", err)
	}
	if status.State != impl.OrderCompleted || status.SettledAt != 0 || status.Sequence != 1 {
		t.Fatalf("status = %+v, want a completed order settled at tick 0", status)
	}
	available, err := ledger.Available("herb")
	if err != nil || available != 10 {
		t.Fatalf("Available(herb) = %d/%v, want the whole budget back", available, err)
	}
	if ledger.PendingCount() != 0 || ledger.ReservedOrderCount() != 0 || ledger.TrackedCount() != 1 {
		t.Fatalf("counts = pending %d reserved %d tracked %d, want one completed shell",
			ledger.PendingCount(), ledger.ReservedOrderCount(), ledger.TrackedCount())
	}
	events, err := ledger.RecentEvents(10)
	if err != nil {
		t.Fatalf("RecentEvents() failed: %v", err)
	}
	if len(events) != 2 || events[0].Kind != "complete" || events[1].Kind != "enqueue" {
		t.Fatalf("RecentEvents() = %+v, want completion newest first", events)
	}
	if _, err := ledger.Position("order-1"); !errors.Is(err, impl.ErrOrderSettled) {
		t.Fatalf("Position(completed) = %v, want %v", err, impl.ErrOrderSettled)
	}
}

func TestCraftCancelReleasesReservation(t *testing.T) {
	ledger := impl.NewCraftQueueLedger(craftTestConfig())
	mustEnqueueCraft(t, ledger, craftSpec("order-1", "potion", 0,
		impl.MaterialLine{MaterialID: "herb", Quantity: 4},
	))
	stamp, err := ledger.Cancel("order-1")
	if err != nil {
		t.Fatalf("Cancel() failed: %v", err)
	}
	want := impl.OrderStamp{
		OrderID:    "order-1",
		RecipeID:   "potion",
		Priority:   0,
		Sequence:   1,
		State:      impl.OrderCancelled,
		EnqueuedAt: 0,
		SettledAt:  0,
	}
	if stamp != want {
		t.Fatalf("Cancel() = %+v, want %+v", stamp, want)
	}
	herb, err := ledger.ReservedOf("herb")
	if err != nil {
		t.Fatalf("ReservedOf(herb) failed: %v", err)
	}
	wantHerb := impl.MaterialStamp{MaterialID: "herb", Budget: 10, Reserved: 0, Available: 10, Orders: 0}
	if herb != wantHerb {
		t.Fatalf("ReservedOf(herb) = %+v, want %+v", herb, wantHerb)
	}
	if ledger.PendingCount() != 0 || ledger.ReservedOrderCount() != 0 || ledger.TrackedCount() != 1 {
		t.Fatalf("counts = pending %d reserved %d tracked %d, want one cancelled shell",
			ledger.PendingCount(), ledger.ReservedOrderCount(), ledger.TrackedCount())
	}
	if got := ledger.Stats().Cancels; got != 1 {
		t.Fatalf("Stats().Cancels = %d, want 1", got)
	}
}

func TestCraftReserveMoreAddsMaterial(t *testing.T) {
	ledger := impl.NewCraftQueueLedger(craftTestConfig())
	mustEnqueueCraft(t, ledger, craftSpec("order-1", "potion", 0,
		impl.MaterialLine{MaterialID: "herb", Quantity: 2},
	))
	reserved, err := ledger.ReserveMore("order-1", []impl.MaterialLine{
		{MaterialID: "herb", Quantity: 3},
		{MaterialID: "water", Quantity: 1},
	})
	if err != nil {
		t.Fatalf("ReserveMore() failed: %v", err)
	}
	wantReserved := impl.BatchReserve{OrderID: "order-1", Lines: 2, ReservedAt: 0, Generation: 1}
	if reserved != wantReserved {
		t.Fatalf("ReserveMore() = %+v, want %+v", reserved, wantReserved)
	}
	lines, err := ledger.MaterialsOf("order-1")
	if err != nil {
		t.Fatalf("MaterialsOf() failed: %v", err)
	}
	wantLines := []impl.MaterialLine{
		{MaterialID: "herb", Quantity: 5},
		{MaterialID: "water", Quantity: 1},
	}
	if !reflect.DeepEqual(lines, wantLines) {
		t.Fatalf("MaterialsOf() = %+v, want merged %+v", lines, wantLines)
	}
	herb, err := ledger.ReservedOf("herb")
	if err != nil {
		t.Fatalf("ReservedOf(herb) failed: %v", err)
	}
	wantHerb := impl.MaterialStamp{MaterialID: "herb", Budget: 10, Reserved: 5, Available: 5, Orders: 1}
	if herb != wantHerb {
		t.Fatalf("ReservedOf(herb) = %+v, want %+v", herb, wantHerb)
	}
	water, err := ledger.Available("water")
	if err != nil || water != 9 {
		t.Fatalf("Available(water) = %d/%v, want 9", water, err)
	}
	if got := ledger.Stats().Reserves; got != 1 {
		t.Fatalf("Stats().Reserves = %d, want 1", got)
	}
}

func TestCraftEnqueueRejectsDuplicateAndInvalid(t *testing.T) {
	ledger := impl.NewCraftQueueLedger(craftTestConfig())
	mustEnqueueCraft(t, ledger, craftSpec("order-1", "potion", 0,
		impl.MaterialLine{MaterialID: "herb", Quantity: 1},
	))

	if _, err := ledger.Enqueue(craftSpec("order-1", "potion", 0, impl.MaterialLine{MaterialID: "herb", Quantity: 1})); !errors.Is(err, impl.ErrOrderExists) {
		t.Fatalf("Enqueue(duplicate) = %v, want %v", err, impl.ErrOrderExists)
	}
	if _, err := ledger.Enqueue(craftSpec("", "potion", 0, impl.MaterialLine{MaterialID: "herb", Quantity: 1})); !errors.Is(err, impl.ErrInvalidOrder) {
		t.Fatalf("Enqueue(empty order) = %v, want %v", err, impl.ErrInvalidOrder)
	}
	if _, err := ledger.Enqueue(craftSpec("order-2", "BAD RECIPE", 0, impl.MaterialLine{MaterialID: "herb", Quantity: 1})); !errors.Is(err, impl.ErrInvalidRecipe) {
		t.Fatalf("Enqueue(bad recipe) = %v, want %v", err, impl.ErrInvalidRecipe)
	}
	if _, err := ledger.Enqueue(craftSpec("order-2", "potion", 5, impl.MaterialLine{MaterialID: "herb", Quantity: 1})); !errors.Is(err, impl.ErrInvalidPriority) {
		t.Fatalf("Enqueue(bad priority) = %v, want %v", err, impl.ErrInvalidPriority)
	}
	if _, err := ledger.Enqueue(craftSpec("order-2", "potion", 0)); !errors.Is(err, impl.ErrInvalidMaterial) {
		t.Fatalf("Enqueue(no materials) = %v, want %v", err, impl.ErrInvalidMaterial)
	}
	stats := ledger.Stats()
	if stats.Enqueued != 1 || stats.Duplicates != 1 || stats.Invalid != 4 || stats.Tracked != 1 {
		t.Fatalf("stats = %+v, want one enqueue, one duplicate and four invalid attempts", stats)
	}
}

func TestCraftCompleteRejectsSettledAndUnknown(t *testing.T) {
	ledger := impl.NewCraftQueueLedger(craftTestConfig())
	if _, err := ledger.Complete("order-9"); !errors.Is(err, impl.ErrOrderUnknown) {
		t.Fatalf("Complete(unknown) = %v, want %v", err, impl.ErrOrderUnknown)
	}
	if _, err := ledger.Cancel("order-9"); !errors.Is(err, impl.ErrOrderUnknown) {
		t.Fatalf("Cancel(unknown) = %v, want %v", err, impl.ErrOrderUnknown)
	}
	mustEnqueueCraft(t, ledger, craftSpec("order-1", "potion", 0,
		impl.MaterialLine{MaterialID: "herb", Quantity: 1},
	))
	mustCompleteCraft(t, ledger, "order-1")
	if _, err := ledger.Complete("order-1"); !errors.Is(err, impl.ErrOrderSettled) {
		t.Fatalf("Complete(settled) = %v, want %v", err, impl.ErrOrderSettled)
	}
	if _, err := ledger.Cancel("order-1"); !errors.Is(err, impl.ErrOrderSettled) {
		t.Fatalf("Cancel(settled) = %v, want %v", err, impl.ErrOrderSettled)
	}
	stats := ledger.Stats()
	if stats.Completions != 1 || stats.SettleRejects != 4 || stats.Tracked != 1 {
		t.Fatalf("stats = %+v, want one completion and four settle rejects", stats)
	}
}

func TestCraftReserveRejectsOverBudget(t *testing.T) {
	ledger := impl.NewCraftQueueLedger(craftTestConfig())
	mustEnqueueCraft(t, ledger, craftSpec("order-1", "potion", 0,
		impl.MaterialLine{MaterialID: "herb", Quantity: 6},
	))
	if _, err := ledger.ReserveMore("order-1", []impl.MaterialLine{{MaterialID: "herb", Quantity: 6}}); !errors.Is(err, impl.ErrBudgetExhausted) {
		t.Fatalf("ReserveMore(over budget) = %v, want %v", err, impl.ErrBudgetExhausted)
	}
	herb, err := ledger.ReservedOf("herb")
	if err != nil {
		t.Fatalf("ReservedOf(herb) failed: %v", err)
	}
	wantHerb := impl.MaterialStamp{MaterialID: "herb", Budget: 10, Reserved: 6, Available: 4, Orders: 1}
	if herb != wantHerb {
		t.Fatalf("ReservedOf(herb) = %+v, want the rejected reserve to change nothing", herb)
	}
	if _, err := ledger.ReserveMore("order-9", []impl.MaterialLine{{MaterialID: "herb", Quantity: 1}}); !errors.Is(err, impl.ErrOrderUnknown) {
		t.Fatalf("ReserveMore(unknown) = %v, want %v", err, impl.ErrOrderUnknown)
	}
	mustCompleteCraft(t, ledger, "order-1")
	if _, err := ledger.ReserveMore("order-1", []impl.MaterialLine{{MaterialID: "herb", Quantity: 1}}); !errors.Is(err, impl.ErrOrderSettled) {
		t.Fatalf("ReserveMore(settled) = %v, want %v", err, impl.ErrOrderSettled)
	}
	if got := ledger.Stats().ReserveRejects; got != 3 {
		t.Fatalf("Stats().ReserveRejects = %d, want 3", got)
	}
}

func TestCraftCapacityRejectsAndCompactFrees(t *testing.T) {
	cfg := craftTestConfig()
	cfg.MaxTracked = 3
	ledger := impl.NewCraftQueueLedger(cfg)
	mustEnqueueCraft(t, ledger, craftSpec("order-1", "potion", 0, impl.MaterialLine{MaterialID: "herb", Quantity: 1}))
	mustEnqueueCraft(t, ledger, craftSpec("order-2", "potion", 0, impl.MaterialLine{MaterialID: "herb", Quantity: 1}))
	mustCompleteCraft(t, ledger, "order-1")
	third := mustEnqueueCraft(t, ledger, craftSpec("order-3", "tonic", 1, impl.MaterialLine{MaterialID: "water", Quantity: 1}))
	if third.Sequence != 3 {
		t.Fatalf("third enqueue = %+v, want sequence 3", third)
	}
	if _, err := ledger.Enqueue(craftSpec("order-4", "tonic", 1, impl.MaterialLine{MaterialID: "water", Quantity: 1})); !errors.Is(err, impl.ErrCapacity) {
		t.Fatalf("Enqueue(over capacity) = %v, want %v", err, impl.ErrCapacity)
	}
	compacted, err := ledger.Compact()
	if err != nil {
		t.Fatalf("Compact() failed: %v", err)
	}
	if compacted.Freed != 1 || compacted.Remaining != 0 || compacted.Tracked != 2 || compacted.ReservedOrders != 2 {
		t.Fatalf("Compact() = %+v, want one settled shell freed", compacted)
	}
	fourth := mustEnqueueCraft(t, ledger, craftSpec("order-4", "tonic", 1, impl.MaterialLine{MaterialID: "water", Quantity: 1}))
	if fourth.Sequence != 4 {
		t.Fatalf("fourth enqueue = %+v, want sequence 4", fourth)
	}
	if got := ledger.Capacity(); got != 3 {
		t.Fatalf("Capacity() = %d, want 3", got)
	}
	if got := ledger.Stats().Compactions; got != 1 {
		t.Fatalf("Stats().Compactions = %d, want 1", got)
	}
}

func TestCraftMaterialBudgetSharedAcrossOrders(t *testing.T) {
	ledger := impl.NewCraftQueueLedger(craftTestConfig())
	mustEnqueueCraft(t, ledger, craftSpec("order-1", "potion", 0, impl.MaterialLine{MaterialID: "herb", Quantity: 4}))
	mustEnqueueCraft(t, ledger, craftSpec("order-2", "potion", 0, impl.MaterialLine{MaterialID: "herb", Quantity: 4}))
	if available, err := ledger.Available("herb"); err != nil || available != 2 {
		t.Fatalf("Available(herb) = %d/%v, want 2 after two reservations", available, err)
	}
	if _, err := ledger.Enqueue(craftSpec("order-3", "potion", 0, impl.MaterialLine{MaterialID: "herb", Quantity: 3})); !errors.Is(err, impl.ErrBudgetExhausted) {
		t.Fatalf("Enqueue(over material budget) = %v, want %v", err, impl.ErrBudgetExhausted)
	}
	mustCompleteCraft(t, ledger, "order-1")
	if available, err := ledger.Available("herb"); err != nil || available != 6 {
		t.Fatalf("Available(herb) = %d/%v, want 6 after one completion", available, err)
	}
	mustEnqueueCraft(t, ledger, craftSpec("order-3", "potion", 0, impl.MaterialLine{MaterialID: "herb", Quantity: 3}))
	herb, err := ledger.ReservedOf("herb")
	if err != nil {
		t.Fatalf("ReservedOf(herb) failed: %v", err)
	}
	wantHerb := impl.MaterialStamp{MaterialID: "herb", Budget: 10, Reserved: 7, Available: 3, Orders: 2}
	if herb != wantHerb {
		t.Fatalf("ReservedOf(herb) = %+v, want %+v", herb, wantHerb)
	}
	stats := ledger.Stats()
	if stats.Enqueued != 3 || stats.BudgetRejects != 1 {
		t.Fatalf("stats = %+v, want three enqueues and one budget reject", stats)
	}
}

func TestCraftSnapshotRestoreKeepsQueueAndReservations(t *testing.T) {
	ledger := impl.NewCraftQueueLedger(craftTestConfig())
	mustEnqueueCraft(t, ledger, craftSpec("order-1", "potion", 1, impl.MaterialLine{MaterialID: "herb", Quantity: 3}))
	mustEnqueueCraft(t, ledger, craftSpec("order-2", "potion", 1, impl.MaterialLine{MaterialID: "herb", Quantity: 5}))
	if _, err := ledger.Tick(2); err != nil {
		t.Fatalf("Tick(2) failed: %v", err)
	}

	snapshot, err := ledger.Snapshot()
	if err != nil {
		t.Fatalf("Snapshot() failed: %v", err)
	}
	if len(snapshot) == 0 {
		t.Fatalf("Snapshot() returned an empty image")
	}
	mustCompleteCraft(t, ledger, "order-1")
	mustEnqueueCraft(t, ledger, craftSpec("order-3", "tonic", 2, impl.MaterialLine{MaterialID: "water", Quantity: 1}))
	if _, err := ledger.Cancel("order-2"); err != nil {
		t.Fatalf("Cancel(order-2) failed: %v", err)
	}

	if err := ledger.Restore(snapshot); err != nil {
		t.Fatalf("Restore(snapshot) failed: %v", err)
	}
	if got := ledger.Clock(); got != 2 {
		t.Fatalf("Clock() after restore = %d, want 2", got)
	}
	if count := ledger.TrackedCount(); count != 2 {
		t.Fatalf("TrackedCount() after restore = %d, want 2", count)
	}
	if _, err := ledger.Status("order-3"); !errors.Is(err, impl.ErrOrderUnknown) {
		t.Fatalf("Status(order-3) after restore = %v, want unknown", err)
	}
	status, err := ledger.Status("order-2")
	if err != nil {
		t.Fatalf("Status(order-2) after restore failed: %v", err)
	}
	if status.State != impl.OrderPending || status.EnqueuedAt != 0 {
		t.Fatalf("status = %+v, want order-2 pending at tick 0", status)
	}
	herb, err := ledger.ReservedOf("herb")
	if err != nil {
		t.Fatalf("ReservedOf(herb) failed: %v", err)
	}
	wantHerb := impl.MaterialStamp{MaterialID: "herb", Budget: 10, Reserved: 8, Available: 2, Orders: 2}
	if herb != wantHerb {
		t.Fatalf("ReservedOf(herb) = %+v, want %+v", herb, wantHerb)
	}
	position, err := ledger.Position("order-2")
	if err != nil || position != 2 {
		t.Fatalf("Position(order-2) = %d/%v, want 2", position, err)
	}
	completion := mustCompleteCraft(t, ledger, "order-2")
	if len(completion.Consumed) != 1 || completion.Consumed[0] != (impl.MaterialLine{MaterialID: "herb", Quantity: 5}) {
		t.Fatalf("completion after restore = %+v, want the restored reservation consumed", completion)
	}
	if available, err := ledger.Available("herb"); err != nil || available != 7 {
		t.Fatalf("Available(herb) after restore = %d/%v, want 7", available, err)
	}
	stats := ledger.Stats()
	if stats.Restores != 1 || stats.Completions != 1 || stats.Tracked != 2 {
		t.Fatalf("stats = %+v, want one restore and the restored completion", stats)
	}
	if err := ledger.Restore([]byte("broken image")); !errors.Is(err, impl.ErrBadSnapshot) {
		t.Fatalf("Restore(broken) = %v, want %v", err, impl.ErrBadSnapshot)
	}
	if got := ledger.Clock(); got != 2 {
		t.Fatalf("Clock() after broken restore = %d, want the previous state kept", got)
	}
}

func TestCraftConcurrentDistinctCompletions(t *testing.T) {
	cfg := craftTestConfig()
	cfg.MaxTracked = 64
	cfg.MaterialBudget = 64
	ledger := impl.NewCraftQueueLedger(cfg)

	const workers = 24
	for i := 0; i < workers; i++ {
		mustEnqueueCraft(t, ledger, craftSpec(fmt.Sprintf("order-%02d", i), "potion", i%3,
			impl.MaterialLine{MaterialID: "herb", Quantity: 1},
		))
	}

	errs := make(chan error, workers)
	var wg sync.WaitGroup
	for i := 0; i < workers; i++ {
		wg.Add(1)
		go func(i int) {
			defer wg.Done()
			if _, err := ledger.Complete(fmt.Sprintf("order-%02d", i)); err != nil {
				errs <- err
			}
		}(i)
	}
	wg.Wait()
	close(errs)
	for err := range errs {
		t.Fatalf("concurrent distinct completion failed: %v", err)
	}

	stats := ledger.Stats()
	if stats.Completions != workers || stats.Pending != 0 || stats.ReservedOrders != 0 || stats.Tracked != workers {
		t.Fatalf("stats = %+v, want %d independent completions", stats, workers)
	}
	if available, err := ledger.Available("herb"); err != nil || available != 64 {
		t.Fatalf("Available(herb) = %d/%v, want the whole budget back", available, err)
	}
	for i := 0; i < workers; i++ {
		status, err := ledger.Status(fmt.Sprintf("order-%02d", i))
		if err != nil {
			t.Fatalf("Status(order-%02d) failed: %v", i, err)
		}
		if status.State != impl.OrderCompleted || status.SettledAt != 0 {
			t.Fatalf("status = %+v, want one completion per order", status)
		}
	}
	queue, err := ledger.PeekQueue(10)
	if err != nil {
		t.Fatalf("PeekQueue() failed: %v", err)
	}
	if len(queue) != 0 {
		t.Fatalf("PeekQueue() = %+v, want an empty queue", queue)
	}
}
