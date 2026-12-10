package task

import (
	"errors"
	"sync"
	"testing"

	impl "gsb/batch68-go-game-inventory-repair-ledger"
)

func testLedgerConfig() impl.LedgerConfig {
	return impl.LedgerConfig{
		MaxItems:      8,
		MaxOwners:     4,
		MaxDurability: 10,
		MaxScan:       64,
	}
}

func newLedger(t *testing.T) *impl.Ledger {
	t.Helper()
	return impl.NewLedger(testLedgerConfig())
}

func registerItem(t *testing.T, ledger *impl.Ledger, item, owner string, max int32) {
	t.Helper()
	if err := ledger.RegisterItem(impl.ItemSpec{ID: item, Owner: owner, MaxDurability: max}); err != nil {
		t.Fatalf("RegisterItem(%s, %s, %d): %v", item, owner, max, err)
	}
}

func damageItem(t *testing.T, ledger *impl.Ledger, item string, points int32) impl.ItemView {
	t.Helper()
	view, err := ledger.Damage(item, points)
	if err != nil {
		t.Fatalf("Damage(%s, %d): %v", item, points, err)
	}
	return view
}

func repairItem(t *testing.T, ledger *impl.Ledger, item string, points int32) impl.RepairReport {
	t.Helper()
	report, err := ledger.Repair(item, points)
	if err != nil {
		t.Fatalf("Repair(%s, %d): %v", item, points, err)
	}
	return report
}

func TestNewLedgerAdvertisesEmptyState(t *testing.T) {
	ledger := newLedger(t)
	if got := ledger.Config(); got != testLedgerConfig() {
		t.Fatalf("Config() = %+v, want %+v", got, testLedgerConfig())
	}
	if got := ledger.Stock(); got != 0 {
		t.Fatalf("Stock() = %d, want 0", got)
	}
	if view, ok := ledger.ItemState("i1"); ok || view.Item != "" {
		t.Fatalf("ItemState(i1) = %+v/%v, want an unknown item", view, ok)
	}
	if durability, ok := ledger.DurabilityOf("i1"); ok || durability != 0 {
		t.Fatalf("DurabilityOf(i1) = %d/%v, want no item", durability, ok)
	}
	if got := ledger.ItemsOf("alice"); len(got) != 0 {
		t.Fatalf("ItemsOf(alice) = %v, want none", got)
	}
	if got := ledger.WornItems("alice", 10, 5); len(got) != 0 {
		t.Fatalf("WornItems(alice, 10, 5) = %v, want none", got)
	}
	if got := ledger.WornCount("alice", 10); got != 0 {
		t.Fatalf("WornCount(alice, 10) = %d, want 0", got)
	}
	if got := ledger.OwnerSize("alice"); got != 0 {
		t.Fatalf("OwnerSize(alice) = %d, want 0", got)
	}
	if got := ledger.ItemCount(); got != 0 {
		t.Fatalf("ItemCount() = %d, want 0", got)
	}
	if got := ledger.OwnerCount(); got != 0 {
		t.Fatalf("OwnerCount() = %d, want 0", got)
	}
	if got := ledger.LastRepair(); got != (impl.RepairReport{}) {
		t.Fatalf("LastRepair() = %+v, want zero", got)
	}
	if got := ledger.LastBatch(); got != (impl.BatchReport{}) {
		t.Fatalf("LastBatch() = %+v, want zero", got)
	}
	if got := ledger.LastCompaction(); got != (impl.CompactionReport{}) {
		t.Fatalf("LastCompaction() = %+v, want zero", got)
	}
	if got := ledger.Summary(); got != (impl.LedgerSummary{}) {
		t.Fatalf("Summary() = %+v, want zero shape", got)
	}
	if got := ledger.Stats(); got != (impl.LedgerStats{}) {
		t.Fatalf("Stats() = %+v, want zero counters", got)
	}
	if got := ledger.Generation(); got != 0 {
		t.Fatalf("Generation() = %d, want 0", got)
	}
	if stock, err := ledger.LoadStock(5); err != nil || stock != 5 {
		t.Fatalf("LoadStock(5) = %d/%v, want 5", stock, err)
	}
	if got := ledger.Generation(); got != 1 {
		t.Fatalf("Generation() = %d, want 1 after loading stock", got)
	}
	registerItem(t, ledger, "i1", "alice", 10)
	view, ok := ledger.ItemState("i1")
	if !ok || view != (impl.ItemView{Item: "i1", Owner: "alice", Durability: 10, Max: 10, Repairs: 0, Revision: 2}) {
		t.Fatalf("ItemState(i1) = %+v/%v, want a full item at revision 2", view, ok)
	}
	if got := ledger.ItemCount(); got != 1 {
		t.Fatalf("ItemCount() = %d, want 1", got)
	}
	if got := ledger.OwnerCount(); got != 1 {
		t.Fatalf("OwnerCount() = %d, want 1", got)
	}
	if got := ledger.Stats().Registered; got != 1 {
		t.Fatalf("Stats().Registered = %d, want 1", got)
	}
}

func TestReconfigureTightensLedgerCapacity(t *testing.T) {
	cfg := testLedgerConfig()
	cfg.MaxItems = 2
	cfg.MaxOwners = 1
	ledger := impl.NewLedger(cfg)
	registerItem(t, ledger, "i1", "alice", 10)
	if err := ledger.RegisterItem(impl.ItemSpec{ID: "i2", Owner: "bob", MaxDurability: 10}); !errors.Is(err, impl.ErrOwnerLimit) {
		t.Fatalf("RegisterItem for a second owner = %v, want ErrOwnerLimit", err)
	}
	if err := ledger.RegisterItem(impl.ItemSpec{ID: "i3", Owner: "alice", MaxDurability: 10}); !errors.Is(err, impl.ErrItemLimit) {
		t.Fatalf("RegisterItem past the item capacity = %v, want ErrItemLimit", err)
	}
	if got := ledger.ItemCount(); got != 1 {
		t.Fatalf("ItemCount() = %d, want the rejected registrations to leave no row", got)
	}
	if err := ledger.Reconfigure(testLedgerConfig()); err != nil {
		t.Fatalf("Reconfigure: %v", err)
	}
	if got := ledger.Config(); got != testLedgerConfig() {
		t.Fatalf("Config() = %+v, want %+v", got, testLedgerConfig())
	}
	registerItem(t, ledger, "i2", "bob", 10)
	registerItem(t, ledger, "i3", "alice", 10)
	if got := ledger.ItemCount(); got != 3 {
		t.Fatalf("ItemCount() = %d, want 3 after widening", got)
	}
	if got := ledger.OwnerCount(); got != 2 {
		t.Fatalf("OwnerCount() = %d, want 2", got)
	}
	stats := ledger.Stats()
	if stats.Registered != 3 || stats.Rejected != 2 {
		t.Fatalf("Stats() = %+v, want three registrations and two rejections", stats)
	}
	if got := ledger.Generation(); got != 3 {
		t.Fatalf("Generation() = %d, want 3", got)
	}
}

func TestRegisterItemRejectsDegenerateSpecs(t *testing.T) {
	ledger := newLedger(t)
	registerItem(t, ledger, "i1", "alice", 10)
	specs := []impl.ItemSpec{
		{ID: "", Owner: "alice", MaxDurability: 10},
		{ID: "x1", Owner: "", MaxDurability: 10},
		{ID: "x2", Owner: "alice", MaxDurability: 0},
		{ID: "x3", Owner: "alice", MaxDurability: 11},
	}
	for _, spec := range specs {
		if err := ledger.RegisterItem(spec); !errors.Is(err, impl.ErrLedgerArgument) {
			t.Fatalf("RegisterItem(%+v) = %v, want ErrLedgerArgument", spec, err)
		}
	}
	if err := ledger.RegisterItem(impl.ItemSpec{ID: "i1", Owner: "bob", MaxDurability: 10}); !errors.Is(err, impl.ErrDuplicateItem) {
		t.Fatalf("repeated RegisterItem = %v, want ErrDuplicateItem", err)
	}
	if got := ledger.ItemCount(); got != 1 {
		t.Fatalf("ItemCount() = %d, want only i1", got)
	}
	if got := ledger.OwnerCount(); got != 1 {
		t.Fatalf("OwnerCount() = %d, want only alice", got)
	}
	if got := ledger.Stats().Rejected; got != 5 {
		t.Fatalf("Stats().Rejected = %d, want 5", got)
	}
	if got := ledger.Generation(); got != 1 {
		t.Fatalf("Generation() = %d, want rejected registrations to leave the revision at 1", got)
	}
}

func TestRegisterItemIssuesDurability(t *testing.T) {
	ledger := newLedger(t)
	registerItem(t, ledger, "i1", "alice", 8)
	view, ok := ledger.ItemState("i1")
	if !ok || view != (impl.ItemView{Item: "i1", Owner: "alice", Durability: 8, Max: 8, Repairs: 0, Revision: 1}) {
		t.Fatalf("ItemState(i1) = %+v/%v, want a full item at revision 1", view, ok)
	}
	if durability, ok := ledger.DurabilityOf("i1"); !ok || durability != 8 {
		t.Fatalf("DurabilityOf(i1) = %d/%v, want 8", durability, ok)
	}
	if durability, ok := ledger.DurabilityOf("ghost"); ok || durability != 0 {
		t.Fatalf("DurabilityOf(ghost) = %d/%v, want no item", durability, ok)
	}
	if items := ledger.ItemsOf("alice"); len(items) != 1 || items[0] != view {
		t.Fatalf("ItemsOf(alice) = %v, want the registered item", items)
	}
	if got := ledger.OwnerSize("alice"); got != 1 {
		t.Fatalf("OwnerSize(alice) = %d, want 1", got)
	}
	if got := ledger.OwnerSize("ghost"); got != 0 {
		t.Fatalf("OwnerSize(ghost) = %d, want 0", got)
	}
	if got := ledger.ItemCount(); got != 1 {
		t.Fatalf("ItemCount() = %d, want 1", got)
	}
	if got := ledger.OwnerCount(); got != 1 {
		t.Fatalf("OwnerCount() = %d, want 1", got)
	}
	if got := ledger.Summary(); got != (impl.LedgerSummary{Items: 1, Owners: 1, Worn: 0, Stock: 0, Revision: 1}) {
		t.Fatalf("Summary() = %+v, want one full item", got)
	}
	stats := ledger.Stats()
	if stats.Registered != 1 || stats.Items != 1 || stats.Owners != 1 || stats.Worn != 0 {
		t.Fatalf("Stats() = %+v, want one registered item", stats)
	}
}

func TestDamageLowersDurability(t *testing.T) {
	ledger := newLedger(t)
	registerItem(t, ledger, "i1", "alice", 10)
	view := damageItem(t, ledger, "i1", 4)
	if view != (impl.ItemView{Item: "i1", Owner: "alice", Durability: 6, Max: 10, Repairs: 0, Revision: 2}) {
		t.Fatalf("Damage(i1, 4) = %+v, want durability 6 at revision 2", view)
	}
	if got := ledger.WornCount("alice", 6); got != 1 {
		t.Fatalf("WornCount(alice, 6) = %d, want 1", got)
	}
	if got := ledger.WornCount("alice", 5); got != 0 {
		t.Fatalf("WornCount(alice, 5) = %d, want 0", got)
	}
	if items := ledger.WornItems("alice", 6, 5); len(items) != 1 || items[0].Item != "i1" {
		t.Fatalf("WornItems(alice, 6, 5) = %v, want i1", items)
	}
	view = damageItem(t, ledger, "i1", 100)
	if view.Durability != 0 || view.Revision != 3 {
		t.Fatalf("Damage(i1, 100) = %+v, want a broken item at revision 3", view)
	}
	if got := ledger.WornCount("alice", 0); got != 1 {
		t.Fatalf("WornCount(alice, 0) = %d, want 1", got)
	}
	if got := ledger.Summary().Worn; got != 1 {
		t.Fatalf("Summary().Worn = %d, want 1", got)
	}
	if got := ledger.Stats().Damaged; got != 2 {
		t.Fatalf("Stats().Damaged = %d, want 2", got)
	}
	if got := ledger.Generation(); got != 3 {
		t.Fatalf("Generation() = %d, want 3", got)
	}
}

func TestRepairRestoresWornItem(t *testing.T) {
	ledger := newLedger(t)
	if stock, err := ledger.LoadStock(20); err != nil || stock != 20 {
		t.Fatalf("LoadStock(20) = %d/%v, want 20", stock, err)
	}
	registerItem(t, ledger, "i1", "alice", 10)
	damageItem(t, ledger, "i1", 6)
	report := repairItem(t, ledger, "i1", 5)
	if report.Item != "i1" || report.Owner != "alice" || report.Requested != 5 || report.Applied != 5 || report.Charged != 5 || report.Durability != 9 || report.Stock != 15 || report.Revision != 4 {
		t.Fatalf("Repair(i1, 5) = %+v, want five points applied at revision 4", report)
	}
	if report.Scanned < 1 || report.Scanned > testLedgerConfig().MaxScan {
		t.Fatalf("Repair scanned %d entries, want between 1 and %d", report.Scanned, testLedgerConfig().MaxScan)
	}
	view, ok := ledger.ItemState("i1")
	if !ok || view.Durability != 9 || view.Repairs != 1 || view.Revision != 4 {
		t.Fatalf("ItemState(i1) = %+v/%v, want durability 9 after one repair", view, ok)
	}
	report = repairItem(t, ledger, "i1", 5)
	if report.Applied != 1 || report.Charged != 1 || report.Durability != 10 || report.Stock != 14 || report.Revision != 5 {
		t.Fatalf("Repair(i1, 5) on nearly full item = %+v, want the charge capped at one point", report)
	}
	if got := ledger.Stock(); got != 14 {
		t.Fatalf("Stock() = %d, want 14", got)
	}
	if got := ledger.LastRepair(); got != report {
		t.Fatalf("LastRepair() = %+v, want the second report", got)
	}
	if got := ledger.Stats().Repaired; got != 2 {
		t.Fatalf("Stats().Repaired = %d, want 2", got)
	}
	if got := ledger.Generation(); got != 5 {
		t.Fatalf("Generation() = %d, want 5", got)
	}
}

func TestRepairRejectsFullAndUnknown(t *testing.T) {
	ledger := newLedger(t)
	if _, err := ledger.LoadStock(10); err != nil {
		t.Fatalf("LoadStock(10): %v", err)
	}
	registerItem(t, ledger, "i1", "alice", 10)
	if _, err := ledger.Repair("i1", 3); !errors.Is(err, impl.ErrNotWorn) {
		t.Fatalf("Repair on a full item = %v, want ErrNotWorn", err)
	}
	if _, err := ledger.Repair("ghost", 1); !errors.Is(err, impl.ErrUnknownItem) {
		t.Fatalf("Repair on an unknown item = %v, want ErrUnknownItem", err)
	}
	if _, err := ledger.Repair("i1", 0); !errors.Is(err, impl.ErrLedgerArgument) {
		t.Fatalf("Repair with zero points = %v, want ErrLedgerArgument", err)
	}
	damageItem(t, ledger, "i1", 5)
	if _, err := ledger.Repair("i1", -1); !errors.Is(err, impl.ErrLedgerArgument) {
		t.Fatalf("Repair with negative points = %v, want ErrLedgerArgument", err)
	}
	if got := ledger.Stock(); got != 10 {
		t.Fatalf("Stock() = %d, want rejected repairs to leave the stock untouched", got)
	}
	if view, ok := ledger.ItemState("i1"); !ok || view.Durability != 5 {
		t.Fatalf("ItemState(i1) = %+v/%v, want durability 5", view, ok)
	}
	if got := ledger.Stats().Rejected; got != 4 {
		t.Fatalf("Stats().Rejected = %d, want 4", got)
	}
	if got := ledger.Generation(); got != 3 {
		t.Fatalf("Generation() = %d, want 3", got)
	}
}

func TestRepairRejectsInsufficientStock(t *testing.T) {
	ledger := newLedger(t)
	if _, err := ledger.LoadStock(2); err != nil {
		t.Fatalf("LoadStock(2): %v", err)
	}
	registerItem(t, ledger, "i1", "alice", 10)
	damageItem(t, ledger, "i1", 8)
	if _, err := ledger.Repair("i1", 5); !errors.Is(err, impl.ErrStockLow) {
		t.Fatalf("Repair beyond the stock = %v, want ErrStockLow", err)
	}
	if view, ok := ledger.ItemState("i1"); !ok || view.Durability != 2 {
		t.Fatalf("ItemState(i1) = %+v/%v, want the durability unchanged", view, ok)
	}
	if got := ledger.Stock(); got != 2 {
		t.Fatalf("Stock() = %d, want the rejected repair to charge nothing", got)
	}
	if got := ledger.LastRepair(); got != (impl.RepairReport{}) {
		t.Fatalf("LastRepair() = %+v, want zero after a rejected repair", got)
	}
	if got := ledger.Stats().Rejected; got != 1 {
		t.Fatalf("Stats().Rejected = %d, want 1", got)
	}
	if got := ledger.Generation(); got != 3 {
		t.Fatalf("Generation() = %d, want 3", got)
	}
}

func TestTransferMovesOwnerIndex(t *testing.T) {
	ledger := newLedger(t)
	registerItem(t, ledger, "i1", "alice", 10)
	registerItem(t, ledger, "i2", "alice", 10)
	view, err := ledger.Transfer("i1", "bob")
	if err != nil {
		t.Fatalf("Transfer(i1, bob): %v", err)
	}
	if view != (impl.ItemView{Item: "i1", Owner: "bob", Durability: 10, Max: 10, Repairs: 0, Revision: 3}) {
		t.Fatalf("Transfer(i1, bob) = %+v, want the item moved at revision 3", view)
	}
	if items := ledger.ItemsOf("alice"); len(items) != 1 || items[0].Item != "i2" {
		t.Fatalf("ItemsOf(alice) = %v, want only i2", items)
	}
	if got := ledger.OwnerSize("bob"); got != 1 {
		t.Fatalf("OwnerSize(bob) = %d, want 1", got)
	}
	if got := ledger.OwnerCount(); got != 2 {
		t.Fatalf("OwnerCount() = %d, want 2", got)
	}
	view, err = ledger.Transfer("i1", "alice")
	if err != nil {
		t.Fatalf("Transfer(i1, alice): %v", err)
	}
	if view.Owner != "alice" || view.Revision != 4 {
		t.Fatalf("Transfer(i1, alice) = %+v, want the item back at revision 4", view)
	}
	if got := ledger.OwnerCount(); got != 1 {
		t.Fatalf("OwnerCount() = %d, want the empty owner dropped", got)
	}
	if _, err := ledger.Transfer("ghost", "alice"); !errors.Is(err, impl.ErrUnknownItem) {
		t.Fatalf("Transfer of an unknown item = %v, want ErrUnknownItem", err)
	}
	if _, err := ledger.Transfer("i1", ""); !errors.Is(err, impl.ErrLedgerArgument) {
		t.Fatalf("Transfer to an empty owner = %v, want ErrLedgerArgument", err)
	}
	stats := ledger.Stats()
	if stats.Transferred != 2 || stats.Rejected != 2 {
		t.Fatalf("Stats() = %+v, want two transfers and two rejections", stats)
	}
	if got := ledger.Generation(); got != 4 {
		t.Fatalf("Generation() = %d, want 4", got)
	}
}

func TestRepairAllWorksWorstFirst(t *testing.T) {
	ledger := newLedger(t)
	if _, err := ledger.LoadStock(10); err != nil {
		t.Fatalf("LoadStock(10): %v", err)
	}
	registerItem(t, ledger, "a", "alice", 10)
	registerItem(t, ledger, "b", "alice", 10)
	registerItem(t, ledger, "c", "alice", 10)
	damageItem(t, ledger, "b", 8)
	damageItem(t, ledger, "c", 5)
	report, err := ledger.RepairAll("alice", 2)
	if err != nil {
		t.Fatalf("RepairAll(alice, 2): %v", err)
	}
	if report != (impl.BatchReport{Owner: "alice", Limit: 2, Scanned: 2, Repaired: 2, Applied: 10, Charged: 10, Remaining: 1, Revision: 7}) {
		t.Fatalf("RepairAll(alice, 2) = %+v, want b repaired fully and c partially", report)
	}
	if view, ok := ledger.ItemState("b"); !ok || view.Durability != 10 {
		t.Fatalf("ItemState(b) = %+v/%v, want b repaired fully first", view, ok)
	}
	if view, ok := ledger.ItemState("c"); !ok || view.Durability != 7 {
		t.Fatalf("ItemState(c) = %+v/%v, want c repaired with the remaining two points", view, ok)
	}
	if view, ok := ledger.ItemState("a"); !ok || view.Durability != 10 {
		t.Fatalf("ItemState(a) = %+v/%v, want the full item untouched", view, ok)
	}
	if got := ledger.Stock(); got != 0 {
		t.Fatalf("Stock() = %d, want 0", got)
	}
	if got := ledger.LastBatch(); got != report {
		t.Fatalf("LastBatch() = %+v, want the reported pass", got)
	}
	if got := ledger.Generation(); got != 7 {
		t.Fatalf("Generation() = %d, want 7", got)
	}
}

func TestRepairAllRespectsLimit(t *testing.T) {
	ledger := newLedger(t)
	if _, err := ledger.LoadStock(6); err != nil {
		t.Fatalf("LoadStock(6): %v", err)
	}
	registerItem(t, ledger, "d", "alice", 10)
	registerItem(t, ledger, "e", "alice", 10)
	damageItem(t, ledger, "d", 5)
	damageItem(t, ledger, "e", 5)
	report, err := ledger.RepairAll("alice", 1)
	if err != nil {
		t.Fatalf("RepairAll(alice, 1): %v", err)
	}
	if report != (impl.BatchReport{Owner: "alice", Limit: 1, Scanned: 1, Repaired: 1, Applied: 5, Charged: 5, Remaining: 1, Revision: 6}) {
		t.Fatalf("RepairAll(alice, 1) = %+v, want only d repaired", report)
	}
	if view, ok := ledger.ItemState("d"); !ok || view.Durability != 10 {
		t.Fatalf("ItemState(d) = %+v/%v, want d repaired fully", view, ok)
	}
	if view, ok := ledger.ItemState("e"); !ok || view.Durability != 5 {
		t.Fatalf("ItemState(e) = %+v/%v, want e untouched", view, ok)
	}
	report, err = ledger.RepairAll("alice", 2)
	if err != nil {
		t.Fatalf("second RepairAll(alice, 2): %v", err)
	}
	if report.Scanned != 1 || report.Repaired != 1 || report.Applied != 1 || report.Charged != 1 || report.Remaining != 1 || report.Revision != 7 {
		t.Fatalf("second RepairAll(alice, 2) = %+v, want the last stock point spent on e", report)
	}
	if view, ok := ledger.ItemState("e"); !ok || view.Durability != 6 {
		t.Fatalf("ItemState(e) = %+v/%v, want e repaired by one point", view, ok)
	}
	if got := ledger.Stock(); got != 0 {
		t.Fatalf("Stock() = %d, want 0", got)
	}
	if _, err := ledger.RepairAll("ghost", 1); !errors.Is(err, impl.ErrUnknownOwner) {
		t.Fatalf("RepairAll on an unknown owner = %v, want ErrUnknownOwner", err)
	}
}

func TestRemoveItemDropsRow(t *testing.T) {
	ledger := newLedger(t)
	registerItem(t, ledger, "i1", "alice", 10)
	registerItem(t, ledger, "i2", "alice", 10)
	view, err := ledger.RemoveItem("i1")
	if err != nil {
		t.Fatalf("RemoveItem(i1): %v", err)
	}
	if view != (impl.ItemView{Item: "i1", Owner: "alice", Durability: 10, Max: 10, Repairs: 0, Revision: 3}) {
		t.Fatalf("RemoveItem(i1) = %+v, want the removed row at revision 3", view)
	}
	if _, ok := ledger.ItemState("i1"); ok {
		t.Fatal("a removed item is still visible")
	}
	if items := ledger.ItemsOf("alice"); len(items) != 1 || items[0].Item != "i2" {
		t.Fatalf("ItemsOf(alice) = %v, want only i2", items)
	}
	if got := ledger.ItemCount(); got != 1 {
		t.Fatalf("ItemCount() = %d, want 1", got)
	}
	if got := ledger.OwnerSize("alice"); got != 1 {
		t.Fatalf("OwnerSize(alice) = %d, want 1", got)
	}
	if _, err := ledger.RemoveItem("i1"); !errors.Is(err, impl.ErrUnknownItem) {
		t.Fatalf("repeated RemoveItem = %v, want ErrUnknownItem", err)
	}
	stats := ledger.Stats()
	if stats.Removed != 1 || stats.Rejected != 1 {
		t.Fatalf("Stats() = %+v, want one removal and one rejection", stats)
	}
	if got := ledger.Generation(); got != 3 {
		t.Fatalf("Generation() = %d, want 3", got)
	}
}

func TestCompactFoldsRemovedRows(t *testing.T) {
	ledger := newLedger(t)
	registerItem(t, ledger, "i1", "alice", 10)
	registerItem(t, ledger, "i2", "alice", 10)
	if _, err := ledger.RemoveItem("i1"); err != nil {
		t.Fatalf("RemoveItem(i1): %v", err)
	}
	if _, err := ledger.RemoveItem("i2"); err != nil {
		t.Fatalf("RemoveItem(i2): %v", err)
	}
	report, err := ledger.Compact()
	if err != nil {
		t.Fatalf("Compact: %v", err)
	}
	if report != (impl.CompactionReport{Revision: 5, Before: 2, After: 0, Dropped: 2}) {
		t.Fatalf("Compact() = %+v, want two removed rows folded at revision 5", report)
	}
	report, err = ledger.Compact()
	if err != nil {
		t.Fatalf("second Compact: %v", err)
	}
	if report != (impl.CompactionReport{Revision: 5, Before: 0, After: 0, Dropped: 0}) {
		t.Fatalf("second Compact() = %+v, want no change at revision 5", report)
	}
	if got := ledger.LastCompaction(); got.Revision != 5 || got.Dropped != 0 {
		t.Fatalf("LastCompaction() = %+v, want the second pass", got)
	}
	if got := ledger.Stats().Compactions; got != 2 {
		t.Fatalf("Stats().Compactions = %d, want 2", got)
	}
	if got := ledger.Generation(); got != 5 {
		t.Fatalf("Generation() = %d, want 5", got)
	}
}

func TestCheckpointRoundTripKeepsLedger(t *testing.T) {
	ledger := newLedger(t)
	if _, err := ledger.LoadStock(30); err != nil {
		t.Fatalf("LoadStock(30): %v", err)
	}
	registerItem(t, ledger, "i1", "alice", 10)
	registerItem(t, ledger, "i2", "bob", 8)
	damageItem(t, ledger, "i1", 3)
	repairItem(t, ledger, "i1", 2)
	data, err := ledger.Snapshot()
	if err != nil {
		t.Fatalf("Snapshot: %v", err)
	}
	if len(data) < 2 {
		t.Fatalf("Snapshot returned %d bytes, want a complete payload", len(data))
	}
	fresh := impl.NewLedger(impl.LedgerConfig{MaxItems: 5, MaxOwners: 5, MaxDurability: 20, MaxScan: 50})
	if err := fresh.Restore(data); err != nil {
		t.Fatalf("Restore: %v", err)
	}
	if got := fresh.Config(); got.MaxItems != 5 || got.MaxOwners != 5 || got.MaxDurability != 20 || got.MaxScan != 50 {
		t.Fatalf("Config() after restore = %+v, want the target's own bounds", got)
	}
	item, ok := fresh.ItemState("i1")
	if !ok || item != (impl.ItemView{Item: "i1", Owner: "alice", Durability: 9, Max: 10, Repairs: 1, Revision: 5}) {
		t.Fatalf("ItemState(i1) after restore = %+v/%v, want the repaired item", item, ok)
	}
	if item, ok := fresh.ItemState("i2"); !ok || item.Owner != "bob" || item.Durability != 8 || item.Max != 8 {
		t.Fatalf("ItemState(i2) after restore = %+v/%v, want bob's full item", item, ok)
	}
	if got := fresh.Stock(); got != 28 {
		t.Fatalf("Stock() after restore = %d, want 28", got)
	}
	if got := fresh.Summary(); got != (impl.LedgerSummary{Items: 2, Owners: 2, Worn: 1, Stock: 28, Revision: 5}) {
		t.Fatalf("Summary() after restore = %+v, want two items with one worn", got)
	}
	report := repairItem(t, fresh, "i1", 5)
	if report.Applied != 1 || report.Charged != 1 || report.Stock != 27 || report.Revision != 6 {
		t.Fatalf("Repair after restore = %+v, want the last point applied at revision 6", report)
	}
	for i, payload := range [][]byte{nil, []byte("not-a-ledger-snapshot"), data[:len(data)/2]} {
		if err := fresh.Restore(payload); !errors.Is(err, impl.ErrLedgerSnapshot) {
			t.Fatalf("Restore(payload %d, %d bytes) = %v, want ErrLedgerSnapshot", i, len(payload), err)
		}
		if item, ok := fresh.ItemState("i1"); !ok || item.Durability != 10 || item.Repairs != 2 || item.Revision != 6 {
			t.Fatalf("ItemState(i1) after rejected payload %d = %+v/%v, want it unchanged", i, item, ok)
		}
	}
	if got := fresh.Stats().Restores; got != 1 {
		t.Fatalf("Stats().Restores = %d, want 1", got)
	}
}

func TestParallelRepairsOnDistinctItems(t *testing.T) {
	ledger := newLedger(t)
	if _, err := ledger.LoadStock(60); err != nil {
		t.Fatalf("LoadStock(60): %v", err)
	}
	items := []string{"i0", "i1", "i2", "i3", "i4", "i5"}
	for _, item := range items {
		registerItem(t, ledger, item, "alice", 10)
	}
	for _, item := range items {
		damageItem(t, ledger, item, 5)
	}
	var wg sync.WaitGroup
	failures := make(chan error, len(items))
	for _, item := range items {
		wg.Add(1)
		go func(name string) {
			defer wg.Done()
			if _, err := ledger.Repair(name, 5); err != nil {
				failures <- err
			}
		}(item)
	}
	wg.Wait()
	close(failures)
	for err := range failures {
		t.Fatalf("Repair: %v", err)
	}
	for _, item := range items {
		view, ok := ledger.ItemState(item)
		if !ok || view.Durability != 10 || view.Repairs != 1 {
			t.Fatalf("ItemState(%s) = %+v/%v, want it repaired fully", item, view, ok)
		}
	}
	if got := ledger.Stock(); got != 30 {
		t.Fatalf("Stock() = %d, want 30", got)
	}
	if got := ledger.ItemCount(); got != 6 {
		t.Fatalf("ItemCount() = %d, want 6", got)
	}
	if got := ledger.Stats().Repaired; got != 6 {
		t.Fatalf("Stats().Repaired = %d, want 6", got)
	}
	if got := ledger.Generation(); got != 19 {
		t.Fatalf("Generation() = %d, want 19", got)
	}
}
