package task

import (
	"errors"
	"fmt"
	"slices"
	"sync"
	"testing"

	impl "gsb/batch68-go-game-entity-world-migration"
)

func testMigrationConfig() impl.Config {
	return impl.Config{
		MaxWorlds:   4,
		MaxEntities: 8,
		MaxHandles:  16,
		MaxSaveRefs: 6,
		MaxScan:     16,
	}
}

func newMigration(t *testing.T) *impl.EntityWorldMigration {
	t.Helper()
	return impl.NewEntityWorldMigration(testMigrationConfig())
}

func registerWorld(t *testing.T, ledger *impl.EntityWorldMigration, world string) impl.WorldView {
	t.Helper()
	view, err := ledger.RegisterWorld(world)
	if err != nil {
		t.Fatalf("RegisterWorld(%s): %v", world, err)
	}
	return view
}

func bindEntity(t *testing.T, ledger *impl.EntityWorldMigration, world, entity string) impl.BindingView {
	t.Helper()
	view, err := ledger.Bind(world, entity)
	if err != nil {
		t.Fatalf("Bind(%s, %s): %v", world, entity, err)
	}
	return view
}

func migrateEntity(t *testing.T, ledger *impl.EntityWorldMigration, entity, to string) impl.MigrateReceipt {
	t.Helper()
	receipt, err := ledger.Migrate(entity, to)
	if err != nil {
		t.Fatalf("Migrate(%s, %s): %v", entity, to, err)
	}
	checkMigrationScan(t, receipt.Scanned, ledger.Config().MaxScan)
	return receipt
}

func saveSlot(t *testing.T, ledger *impl.EntityWorldMigration, slot, entity string) impl.SaveRefView {
	t.Helper()
	view, err := ledger.SaveRef(slot, entity)
	if err != nil {
		t.Fatalf("SaveRef(%s, %s): %v", slot, entity, err)
	}
	return view
}

func checkMigrationScan(t *testing.T, scanned, max int) {
	t.Helper()
	if scanned < 1 || scanned > max {
		t.Fatalf("operation inspected %d entries, want between 1 and %d", scanned, max)
	}
}

func wantMigrationStrings(t *testing.T, what string, got, want []string) {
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

func TestNewMigrationLedgerReportsEmptyState(t *testing.T) {
	ledger := impl.NewEntityWorldMigration(testMigrationConfig())
	if got := ledger.Config(); got != testMigrationConfig() {
		t.Fatalf("Config() = %+v, want %+v", got, testMigrationConfig())
	}
	if got := ledger.Generation(); got != 0 {
		t.Fatalf("Generation() = %d, want 0", got)
	}
	if got := ledger.WorldCount(); got != 0 {
		t.Fatalf("WorldCount() = %d, want 0", got)
	}
	if got := ledger.Worlds(); len(got) != 0 {
		t.Fatalf("Worlds() = %v, want none", got)
	}
	if view, ok := ledger.World("world-a"); ok || view.World != "" {
		t.Fatalf("World(world-a) = %+v/%v, want an unknown world", view, ok)
	}
	if got := ledger.EntityCount(); got != 0 {
		t.Fatalf("EntityCount() = %d, want 0", got)
	}
	if got := ledger.Entities(); len(got) != 0 {
		t.Fatalf("Entities() = %v, want none", got)
	}
	if view, ok := ledger.Entity("e-1"); ok || view.Entity != "" {
		t.Fatalf("Entity(e-1) = %+v/%v, want an unknown entity", view, ok)
	}
	if view, ok := ledger.Binding("world-a", "e-1"); ok || view.Entity != "" {
		t.Fatalf("Binding(world-a, e-1) = %+v/%v, want no binding", view, ok)
	}
	if view, ok := ledger.Handle("h-1"); ok || view.Handle != "" {
		t.Fatalf("Handle(h-1) = %+v/%v, want an unknown handle", view, ok)
	}
	if _, err := ledger.Resolve("world-a", "h-1"); !errors.Is(err, impl.ErrUnknownWorld) {
		t.Fatalf("Resolve in an unknown world = %v, want ErrUnknownWorld", err)
	}
	if _, err := ledger.SaveRef("", "e-1"); !errors.Is(err, impl.ErrArgument) {
		t.Fatalf("SaveRef with an empty slot = %v, want ErrArgument", err)
	}
	if _, err := ledger.SaveRef("save-1", "e-1"); !errors.Is(err, impl.ErrUnknownEntity) {
		t.Fatalf("SaveRef for an unknown entity = %v, want ErrUnknownEntity", err)
	}
	if _, err := ledger.LoadRef("save-1"); !errors.Is(err, impl.ErrUnknownSlot) {
		t.Fatalf("LoadRef of an unknown slot = %v, want ErrUnknownSlot", err)
	}
	if view, ok := ledger.Ref("save-1"); ok || view.Slot != "" {
		t.Fatalf("Ref(save-1) = %+v/%v, want no reference", view, ok)
	}
	if got := ledger.Refs(); len(got) != 0 {
		t.Fatalf("Refs() = %v, want none", got)
	}
	if view, ok := ledger.OpenMigration(); ok || view.Entity != "" {
		t.Fatalf("OpenMigration() = %+v/%v, want no migration", view, ok)
	}
	if got := ledger.Summary(); got != (impl.Summary{}) {
		t.Fatalf("Summary() = %+v, want zero shape", got)
	}
	if got := ledger.Stats(); got != (impl.Stats{}) {
		t.Fatalf("Stats() = %+v, want zero counters", got)
	}
	if got := ledger.LastMigrate(); got != (impl.MigrateReceipt{}) {
		t.Fatalf("LastMigrate() = %+v, want zero", got)
	}
	if got := ledger.LastLoad(); got != (impl.LoadReport{}) {
		t.Fatalf("LastLoad() = %+v, want zero", got)
	}
	if got := ledger.LastCompact(); got != (impl.CompactReport{}) {
		t.Fatalf("LastCompact() = %+v, want zero", got)
	}
	if err := ledger.Validate(); err != nil {
		t.Fatalf("Validate() on an empty ledger: %v", err)
	}
}

func TestConfigureBoundsAndReconfigure(t *testing.T) {
	ledger := newMigration(t)
	registerWorld(t, ledger, "world-a")
	registerWorld(t, ledger, "world-b")
	bindEntity(t, ledger, "world-a", "e-1")
	bindEntity(t, ledger, "world-a", "e-2")
	tightWorlds := testMigrationConfig()
	tightWorlds.MaxWorlds = 1
	if err := ledger.Configure(tightWorlds); !errors.Is(err, impl.ErrConfig) {
		t.Fatalf("Configure below the registered worlds = %v, want ErrConfig", err)
	}
	tightEntities := testMigrationConfig()
	tightEntities.MaxEntities = 1
	if err := ledger.Configure(tightEntities); !errors.Is(err, impl.ErrConfig) {
		t.Fatalf("Configure below the bound entities = %v, want ErrConfig", err)
	}
	tightHandles := testMigrationConfig()
	tightHandles.MaxHandles = 1
	if err := ledger.Configure(tightHandles); !errors.Is(err, impl.ErrConfig) {
		t.Fatalf("Configure below the retained handles = %v, want ErrConfig", err)
	}
	if err := ledger.Configure(impl.Config{}); !errors.Is(err, impl.ErrConfig) {
		t.Fatalf("Configure with zero bounds = %v, want ErrConfig", err)
	}
	wide := impl.Config{MaxWorlds: 4, MaxEntities: 8, MaxHandles: 16, MaxSaveRefs: 6, MaxScan: 24}
	if err := ledger.Configure(wide); err != nil {
		t.Fatalf("Configure(%+v): %v", wide, err)
	}
	if got := ledger.Config(); got != wide {
		t.Fatalf("Config() = %+v, want %+v", got, wide)
	}
	bindEntity(t, ledger, "world-a", "e-3")
	stats := ledger.Stats()
	if stats.Worlds != 2 || stats.Binds != 3 || stats.Rejected != 4 || stats.Revision != 5 {
		t.Fatalf("Stats() = %+v, want three bindings and four rejections", stats)
	}
	if got := ledger.Generation(); got != 5 {
		t.Fatalf("Generation() = %d, want 5", got)
	}
	if err := ledger.Validate(); err != nil {
		t.Fatalf("Validate(): %v", err)
	}
}

func TestRegisterWorldsAndBindEntities(t *testing.T) {
	ledger := newMigration(t)
	first := registerWorld(t, ledger, "world-a")
	if first != (impl.WorldView{World: "world-a", Generation: 1, Revision: 1}) {
		t.Fatalf("RegisterWorld(world-a) = %+v, want an empty world at generation one", first)
	}
	second := registerWorld(t, ledger, "world-b")
	if second != (impl.WorldView{World: "world-b", Generation: 1, Revision: 2}) {
		t.Fatalf("RegisterWorld(world-b) = %+v, want an empty world at revision two", second)
	}
	binding := bindEntity(t, ledger, "world-a", "e-1")
	if binding != (impl.BindingView{World: "world-a", Entity: "e-1", Handle: "h-1", Generation: 2, Epoch: 1, Revision: 3}) {
		t.Fatalf("Bind(world-a, e-1) = %+v, want the first handle at revision 3", binding)
	}
	bindEntity(t, ledger, "world-a", "e-2")
	bindEntity(t, ledger, "world-b", "e-3")
	if view, ok := ledger.World("world-a"); !ok || view != (impl.WorldView{World: "world-a", Entities: 2, Handles: 2, Generation: 3, Revision: 4}) {
		t.Fatalf("World(world-a) = %+v/%v, want two bindings", view, ok)
	}
	if view, ok := ledger.World("world-b"); !ok || view != (impl.WorldView{World: "world-b", Entities: 1, Handles: 1, Generation: 2, Revision: 5}) {
		t.Fatalf("World(world-b) = %+v/%v, want one binding", view, ok)
	}
	wantMigrationStrings(t, "Worlds()", ledger.Worlds(), []string{"world-a", "world-b"})
	wantMigrationStrings(t, "Bindings(world-a)", ledger.Bindings("world-a"), []string{"e-1", "e-2"})
	wantMigrationStrings(t, "Bindings(world-b)", ledger.Bindings("world-b"), []string{"e-3"})
	wantMigrationStrings(t, "Entities()", ledger.Entities(), []string{"e-1", "e-2", "e-3"})
	if got := ledger.EntityCount(); got != 3 {
		t.Fatalf("EntityCount() = %d, want 3", got)
	}
	if view, ok := ledger.Entity("e-1"); !ok || view != (impl.EntityView{Entity: "e-1", World: "world-a", Handle: "h-1", HandleGeneration: 2, Epoch: 1, Revision: 3}) {
		t.Fatalf("Entity(e-1) = %+v/%v, want the first binding", view, ok)
	}
	if view, ok := ledger.Binding("world-a", "e-1"); !ok || view != binding {
		t.Fatalf("Binding(world-a, e-1) = %+v/%v, want the written binding", view, ok)
	}
	if view, ok := ledger.Binding("world-a", "e-3"); ok || view.Entity != "" {
		t.Fatalf("Binding(world-a, e-3) = %+v/%v, want the entity in another world", view, ok)
	}
	if view, ok := ledger.Handle("h-2"); !ok || view != (impl.BindingView{World: "world-a", Entity: "e-2", Handle: "h-2", Generation: 3, Epoch: 1, Revision: 4}) {
		t.Fatalf("Handle(h-2) = %+v/%v, want the second handle", view, ok)
	}
	if view, ok := ledger.Handle("h-9"); ok || view.Handle != "" {
		t.Fatalf("Handle(h-9) = %+v/%v, want an unknown handle", view, ok)
	}
	if view, err := ledger.Resolve("world-a", "h-1"); err != nil || view != (impl.ResolveView{World: "world-a", Entity: "e-1", Handle: "h-1", Generation: 2, Epoch: 1, Revision: 3}) {
		t.Fatalf("Resolve(world-a, h-1) = %+v/%v, want the live binding", view, err)
	}
	if _, err := ledger.RegisterWorld("world-a"); !errors.Is(err, impl.ErrDuplicateWorld) {
		t.Fatalf("repeated RegisterWorld = %v, want ErrDuplicateWorld", err)
	}
	if _, err := ledger.Bind("world-a", "e-1"); !errors.Is(err, impl.ErrDuplicateEntity) {
		t.Fatalf("repeated Bind = %v, want ErrDuplicateEntity", err)
	}
	stats := ledger.Stats()
	if stats.Worlds != 2 || stats.Binds != 3 || stats.Rejected != 2 || stats.Revision != 5 || stats.Epoch != 1 {
		t.Fatalf("Stats() = %+v, want three bindings and two rejections", stats)
	}
	if err := ledger.Validate(); err != nil {
		t.Fatalf("Validate(): %v", err)
	}
}

func TestMigrateRetiresHandleAndRebinds(t *testing.T) {
	ledger := newMigration(t)
	registerWorld(t, ledger, "world-a")
	registerWorld(t, ledger, "world-b")
	bindEntity(t, ledger, "world-a", "e-1")
	bindEntity(t, ledger, "world-a", "e-2")
	receipt := migrateEntity(t, ledger, "e-1", "world-b")
	receipt.Scanned = 0
	if receipt != (impl.MigrateReceipt{
		Entity: "e-1", From: "world-a", To: "world-b", OldHandle: "h-1", NewHandle: "h-3",
		FromGeneration: 4, ToGeneration: 2, Epoch: 2, Revision: 5,
	}) {
		t.Fatalf("Migrate(e-1, world-b) = %+v, want the fresh handle at epoch two", receipt)
	}
	if view, ok := ledger.Entity("e-1"); !ok || view != (impl.EntityView{Entity: "e-1", World: "world-b", Handle: "h-3", HandleGeneration: 2, Epoch: 2, Revision: 5}) {
		t.Fatalf("Entity(e-1) = %+v/%v, want the migrated binding", view, ok)
	}
	if view, ok := ledger.Binding("world-b", "e-1"); !ok || view != (impl.BindingView{World: "world-b", Entity: "e-1", Handle: "h-3", Generation: 2, Epoch: 2, Revision: 5}) {
		t.Fatalf("Binding(world-b, e-1) = %+v/%v, want the live target binding", view, ok)
	}
	if view, ok := ledger.Binding("world-a", "e-1"); ok || view.Entity != "" {
		t.Fatalf("Binding(world-a, e-1) = %+v/%v, want the source binding retired", view, ok)
	}
	wantMigrationStrings(t, "Bindings(world-a)", ledger.Bindings("world-a"), []string{"e-2"})
	wantMigrationStrings(t, "Bindings(world-b)", ledger.Bindings("world-b"), []string{"e-1"})
	if view, ok := ledger.World("world-a"); !ok || view != (impl.WorldView{World: "world-a", Entities: 1, Handles: 1, Generation: 4, Revision: 4}) {
		t.Fatalf("World(world-a) = %+v/%v, want the source world advanced", view, ok)
	}
	if view, ok := ledger.World("world-b"); !ok || view != (impl.WorldView{World: "world-b", Entities: 1, Handles: 1, Generation: 2, Revision: 5}) {
		t.Fatalf("World(world-b) = %+v/%v, want the target world advanced", view, ok)
	}
	if got := ledger.Summary(); got != (impl.Summary{Worlds: 2, Entities: 2, Live: 2, Retired: 1, Refs: 0, Epoch: 2, Revision: 5}) {
		t.Fatalf("Summary() = %+v, want two live bindings and one retired handle", got)
	}
	lastMigrate := ledger.LastMigrate()
	lastMigrate.Scanned = 0
	if lastMigrate != receipt {
		t.Fatalf("LastMigrate() = %+v, want %+v", lastMigrate, receipt)
	}
	stats := ledger.Stats()
	if stats.Worlds != 2 || stats.Binds != 2 || stats.Migrations != 1 || stats.Epoch != 2 || stats.LiveCount != 2 || stats.Retired != 1 || stats.Revision != 5 {
		t.Fatalf("Stats() = %+v, want one migration over two bindings", stats)
	}
	if err := ledger.Validate(); err != nil {
		t.Fatalf("Validate(): %v", err)
	}
}

func TestTwoPhaseMigrationCommitsAndAborts(t *testing.T) {
	ledger := newMigration(t)
	registerWorld(t, ledger, "world-a")
	registerWorld(t, ledger, "world-b")
	bindEntity(t, ledger, "world-a", "e-1")
	bindEntity(t, ledger, "world-b", "e-2")
	view, err := ledger.BeginMigrate("e-1", "world-b")
	if err != nil {
		t.Fatalf("BeginMigrate(e-1, world-b): %v", err)
	}
	checkMigrationScan(t, view.Scanned, ledger.Config().MaxScan)
	view.Scanned = 0
	if view != (impl.MigrationView{Entity: "e-1", From: "world-a", To: "world-b", FromGeneration: 2, ToGeneration: 2, Epoch: 1, Revision: 5}) {
		t.Fatalf("BeginMigrate(e-1, world-b) = %+v, want the captured generations", view)
	}
	if got, ok := ledger.OpenMigration(); !ok || got != view {
		t.Fatalf("OpenMigration() = %+v/%v, want the open migration", got, ok)
	}
	report, err := ledger.CommitMigrate("e-1")
	if err != nil {
		t.Fatalf("CommitMigrate(e-1): %v", err)
	}
	checkMigrationScan(t, report.Scanned, ledger.Config().MaxScan)
	report.Scanned = 0
	if report != (impl.MigrationReport{
		Entity: "e-1", From: "world-a", To: "world-b", OldHandle: "h-1", NewHandle: "h-3",
		FromGeneration: 3, ToGeneration: 3, Epoch: 2, Committed: true, Revision: 6,
	}) {
		t.Fatalf("CommitMigrate(e-1) = %+v, want a committed migration", report)
	}
	if view, ok := ledger.Entity("e-1"); !ok || view.World != "world-b" || view.Handle != "h-3" || view.Epoch != 2 {
		t.Fatalf("Entity(e-1) = %+v/%v, want the committed target binding", view, ok)
	}
	if got, ok := ledger.OpenMigration(); ok || got.Entity != "" {
		t.Fatalf("OpenMigration() after commit = %+v/%v, want no migration", got, ok)
	}
	second, err := ledger.BeginMigrate("e-2", "world-a")
	if err != nil {
		t.Fatalf("BeginMigrate(e-2, world-a): %v", err)
	}
	second.Scanned = 0
	if second != (impl.MigrationView{Entity: "e-2", From: "world-b", To: "world-a", FromGeneration: 3, ToGeneration: 3, Epoch: 2, Revision: 7}) {
		t.Fatalf("BeginMigrate(e-2, world-a) = %+v, want the second open migration", second)
	}
	aborted, err := ledger.AbortMigrate("e-2")
	if err != nil {
		t.Fatalf("AbortMigrate(e-2): %v", err)
	}
	if aborted.Scanned < 1 || aborted.Scanned > ledger.Config().MaxScan {
		t.Fatalf("AbortMigrate inspected %d entries, want within the scan budget", aborted.Scanned)
	}
	aborted.Scanned = 0
	if aborted != (impl.MigrationReport{Entity: "e-2", From: "world-b", To: "world-a", FromGeneration: 3, ToGeneration: 3, Epoch: 2, Aborted: true, Revision: 8}) {
		t.Fatalf("AbortMigrate(e-2) = %+v, want the migration aborted without a move", aborted)
	}
	if view, ok := ledger.Entity("e-2"); !ok || view.World != "world-b" || view.Epoch != 1 {
		t.Fatalf("Entity(e-2) = %+v/%v, want the entity kept in its world", view, ok)
	}
	if got := ledger.Summary(); got != (impl.Summary{Worlds: 2, Entities: 2, Live: 2, Retired: 1, Refs: 0, Epoch: 2, Revision: 8}) {
		t.Fatalf("Summary() = %+v, want two live bindings", got)
	}
	stats := ledger.Stats()
	if stats.Begins != 2 || stats.Commits != 1 || stats.Aborts != 1 || stats.Migrations != 1 || stats.Rejected != 0 || stats.Epoch != 2 || stats.Revision != 8 {
		t.Fatalf("Stats() = %+v, want two begun, one committed and one aborted migration", stats)
	}
	if err := ledger.Validate(); err != nil {
		t.Fatalf("Validate(): %v", err)
	}
}

func TestSaveReferenceResolvesCurrentBinding(t *testing.T) {
	ledger := newMigration(t)
	registerWorld(t, ledger, "world-a")
	bindEntity(t, ledger, "world-a", "e-1")
	ref := saveSlot(t, ledger, "save-1", "e-1")
	if ref != (impl.SaveRefView{Slot: "save-1", Entity: "e-1", World: "world-a", Handle: "h-1", Generation: 2, Epoch: 1, Revision: 3}) {
		t.Fatalf("SaveRef(save-1, e-1) = %+v, want the first binding captured", ref)
	}
	if view, ok := ledger.Ref("save-1"); !ok || view != ref {
		t.Fatalf("Ref(save-1) = %+v/%v, want the written reference", view, ok)
	}
	wantMigrationStrings(t, "Refs()", ledger.Refs(), []string{"save-1"})
	report, err := ledger.LoadRef("save-1")
	if err != nil {
		t.Fatalf("LoadRef(save-1): %v", err)
	}
	checkMigrationScan(t, report.Scanned, ledger.Config().MaxScan)
	report.Scanned = 0
	if report != (impl.LoadReport{
		Slot: "save-1", Entity: "e-1", World: "world-a", Handle: "h-1",
		PreviousWorld: "world-a", PreviousHandle: "h-1", Generation: 2, Epoch: 1, Revision: 3,
	}) {
		t.Fatalf("LoadRef(save-1) = %+v, want the unchanged binding", report)
	}
	lastLoad := ledger.LastLoad()
	lastLoad.Scanned = 0
	if lastLoad != report {
		t.Fatalf("LastLoad() = %+v, want %+v", lastLoad, report)
	}
	if _, err := ledger.SaveRef("save-1", "e-1"); !errors.Is(err, impl.ErrDuplicateSlot) {
		t.Fatalf("repeated SaveRef = %v, want ErrDuplicateSlot", err)
	}
	if _, err := ledger.SaveRef("", "e-1"); !errors.Is(err, impl.ErrArgument) {
		t.Fatalf("SaveRef with an empty slot = %v, want ErrArgument", err)
	}
	if _, err := ledger.SaveRef("save-2", "ghost"); !errors.Is(err, impl.ErrUnknownEntity) {
		t.Fatalf("SaveRef for an unknown entity = %v, want ErrUnknownEntity", err)
	}
	if _, err := ledger.LoadRef("save-9"); !errors.Is(err, impl.ErrUnknownSlot) {
		t.Fatalf("LoadRef of an unknown slot = %v, want ErrUnknownSlot", err)
	}
	stats := ledger.Stats()
	if stats.Refs != 1 || stats.Loads != 1 || stats.Rejected != 4 || stats.Revision != 3 {
		t.Fatalf("Stats() = %+v, want one reference, one load and four rejections", stats)
	}
	if err := ledger.Validate(); err != nil {
		t.Fatalf("Validate(): %v", err)
	}
}

func TestCompactDropsRetiredHandles(t *testing.T) {
	ledger := newMigration(t)
	registerWorld(t, ledger, "world-a")
	registerWorld(t, ledger, "world-b")
	bindEntity(t, ledger, "world-a", "e-1")
	migrateEntity(t, ledger, "e-1", "world-b")
	report, err := ledger.Compact(1)
	if err != nil {
		t.Fatalf("Compact(1): %v", err)
	}
	checkMigrationScan(t, report.Scanned, ledger.Config().MaxScan)
	report.Scanned = 0
	if report != (impl.CompactReport{BeforeEpoch: 1, Before: 1, After: 0, Dropped: 1, Revision: 5}) {
		t.Fatalf("Compact(1) = %+v, want the retired handle dropped", report)
	}
	lastCompact := ledger.LastCompact()
	lastCompact.Scanned = 0
	if lastCompact != report {
		t.Fatalf("LastCompact() = %+v, want %+v", lastCompact, report)
	}
	if view, err := ledger.Resolve("world-b", "h-2"); err != nil || view.Entity != "e-1" {
		t.Fatalf("Resolve(world-b, h-2) = %+v/%v, want the live handle", view, err)
	}
	if got := ledger.Summary(); got != (impl.Summary{Worlds: 2, Entities: 1, Live: 1, Retired: 0, Refs: 0, Epoch: 2, Revision: 5}) {
		t.Fatalf("Summary() = %+v, want the retired handle removed", got)
	}
	stats := ledger.Stats()
	if stats.Compacts != 1 || stats.Migrations != 1 || stats.Retired != 0 || stats.Revision != 5 {
		t.Fatalf("Stats() = %+v, want one compaction over one migration", stats)
	}
	if err := ledger.Validate(); err != nil {
		t.Fatalf("Validate(): %v", err)
	}
}

func TestRejectWorldAndEntityArguments(t *testing.T) {
	ledger := newMigration(t)
	registerWorld(t, ledger, "world-a")
	bindEntity(t, ledger, "world-a", "e-1")
	if _, err := ledger.RegisterWorld(""); !errors.Is(err, impl.ErrArgument) {
		t.Fatalf("RegisterWorld with an empty identifier = %v, want ErrArgument", err)
	}
	if _, err := ledger.RegisterWorld("world-a"); !errors.Is(err, impl.ErrDuplicateWorld) {
		t.Fatalf("repeated RegisterWorld = %v, want ErrDuplicateWorld", err)
	}
	if _, err := ledger.Bind("", "e-1"); !errors.Is(err, impl.ErrArgument) {
		t.Fatalf("Bind with an empty world = %v, want ErrArgument", err)
	}
	if _, err := ledger.Bind("world-a", ""); !errors.Is(err, impl.ErrArgument) {
		t.Fatalf("Bind with an empty entity = %v, want ErrArgument", err)
	}
	if _, err := ledger.Bind("ghost", "e-2"); !errors.Is(err, impl.ErrUnknownWorld) {
		t.Fatalf("Bind into an unknown world = %v, want ErrUnknownWorld", err)
	}
	if _, err := ledger.Bind("world-a", "e-1"); !errors.Is(err, impl.ErrDuplicateEntity) {
		t.Fatalf("repeated Bind = %v, want ErrDuplicateEntity", err)
	}
	if _, err := ledger.Resolve("world-a", ""); !errors.Is(err, impl.ErrArgument) {
		t.Fatalf("Resolve with an empty handle = %v, want ErrArgument", err)
	}
	if _, err := ledger.Resolve("world-a", "h-99"); !errors.Is(err, impl.ErrUnknownHandle) {
		t.Fatalf("Resolve of an unknown handle = %v, want ErrUnknownHandle", err)
	}
	if _, err := ledger.Resolve("ghost", "h-1"); !errors.Is(err, impl.ErrUnknownWorld) {
		t.Fatalf("Resolve in an unknown world = %v, want ErrUnknownWorld", err)
	}
	stats := ledger.Stats()
	if stats.Worlds != 1 || stats.Binds != 1 || stats.Rejected != 9 || stats.Revision != 2 {
		t.Fatalf("Stats() = %+v, want one binding and nine rejections", stats)
	}
	if err := ledger.Validate(); err != nil {
		t.Fatalf("Validate(): %v", err)
	}
}

func TestRejectSaveReferenceArguments(t *testing.T) {
	ledger := newMigration(t)
	registerWorld(t, ledger, "world-a")
	bindEntity(t, ledger, "world-a", "e-1")
	if _, err := ledger.SaveRef("", "e-1"); !errors.Is(err, impl.ErrArgument) {
		t.Fatalf("SaveRef with an empty slot = %v, want ErrArgument", err)
	}
	if _, err := ledger.SaveRef("save-1", ""); !errors.Is(err, impl.ErrArgument) {
		t.Fatalf("SaveRef with an empty entity = %v, want ErrArgument", err)
	}
	if _, err := ledger.SaveRef("save-1", "ghost"); !errors.Is(err, impl.ErrUnknownEntity) {
		t.Fatalf("SaveRef for an unknown entity = %v, want ErrUnknownEntity", err)
	}
	saveSlot(t, ledger, "save-1", "e-1")
	if _, err := ledger.SaveRef("save-1", "e-1"); !errors.Is(err, impl.ErrDuplicateSlot) {
		t.Fatalf("repeated SaveRef = %v, want ErrDuplicateSlot", err)
	}
	saveSlot(t, ledger, "save-2", "e-1")
	if _, err := ledger.LoadRef(""); !errors.Is(err, impl.ErrArgument) {
		t.Fatalf("LoadRef with an empty slot = %v, want ErrArgument", err)
	}
	if _, err := ledger.LoadRef("save-9"); !errors.Is(err, impl.ErrUnknownSlot) {
		t.Fatalf("LoadRef of an unknown slot = %v, want ErrUnknownSlot", err)
	}
	stats := ledger.Stats()
	if stats.Refs != 2 || stats.Rejected != 6 || stats.Revision != 4 {
		t.Fatalf("Stats() = %+v, want two references and six rejections", stats)
	}
	if err := ledger.Validate(); err != nil {
		t.Fatalf("Validate(): %v", err)
	}
}

func TestRejectMigrationStateArguments(t *testing.T) {
	ledger := newMigration(t)
	registerWorld(t, ledger, "world-a")
	registerWorld(t, ledger, "world-b")
	bindEntity(t, ledger, "world-a", "e-1")
	bindEntity(t, ledger, "world-a", "e-2")
	if _, err := ledger.BeginMigrate("", "world-b"); !errors.Is(err, impl.ErrArgument) {
		t.Fatalf("BeginMigrate with an empty entity = %v, want ErrArgument", err)
	}
	if _, err := ledger.BeginMigrate("ghost", "world-b"); !errors.Is(err, impl.ErrUnknownEntity) {
		t.Fatalf("BeginMigrate for an unknown entity = %v, want ErrUnknownEntity", err)
	}
	if _, err := ledger.BeginMigrate("e-1", "ghost"); !errors.Is(err, impl.ErrUnknownWorld) {
		t.Fatalf("BeginMigrate into an unknown world = %v, want ErrUnknownWorld", err)
	}
	if _, err := ledger.BeginMigrate("e-1", "world-a"); !errors.Is(err, impl.ErrArgument) {
		t.Fatalf("BeginMigrate into the current world = %v, want ErrArgument", err)
	}
	if _, err := ledger.BeginMigrate("e-1", "world-b"); err != nil {
		t.Fatalf("BeginMigrate(e-1, world-b): %v", err)
	}
	if _, err := ledger.BeginMigrate("e-2", "world-b"); !errors.Is(err, impl.ErrMigrationBusy) {
		t.Fatalf("second BeginMigrate while one is open = %v, want ErrMigrationBusy", err)
	}
	if _, err := ledger.CommitMigrate("e-2"); !errors.Is(err, impl.ErrNoMigration) {
		t.Fatalf("CommitMigrate for another entity = %v, want ErrNoMigration", err)
	}
	if _, err := ledger.CommitMigrate("ghost"); !errors.Is(err, impl.ErrUnknownEntity) {
		t.Fatalf("CommitMigrate for an unknown entity = %v, want ErrUnknownEntity", err)
	}
	if _, err := ledger.AbortMigrate("e-2"); !errors.Is(err, impl.ErrNoMigration) {
		t.Fatalf("AbortMigrate for another entity = %v, want ErrNoMigration", err)
	}
	if _, err := ledger.AbortMigrate("e-1"); err != nil {
		t.Fatalf("AbortMigrate(e-1): %v", err)
	}
	if _, err := ledger.CommitMigrate("e-1"); !errors.Is(err, impl.ErrNoMigration) {
		t.Fatalf("CommitMigrate after an abort = %v, want ErrNoMigration", err)
	}
	if _, err := ledger.CommitMigrate(""); !errors.Is(err, impl.ErrArgument) {
		t.Fatalf("CommitMigrate with an empty entity = %v, want ErrArgument", err)
	}
	if _, err := ledger.BeginMigrate("e-1", "world-b"); err != nil {
		t.Fatalf("BeginMigrate after the abort: %v", err)
	}
	if _, err := ledger.CommitMigrate("e-1"); err != nil {
		t.Fatalf("CommitMigrate after the second begin: %v", err)
	}
	stats := ledger.Stats()
	if stats.Begins != 2 || stats.Commits != 1 || stats.Aborts != 1 || stats.Migrations != 1 || stats.Rejected != 10 || stats.Revision != 8 {
		t.Fatalf("Stats() = %+v, want ten rejections over one accepted two-phase migration", stats)
	}
	if err := ledger.Validate(); err != nil {
		t.Fatalf("Validate(): %v", err)
	}
}

func TestWorldEntityHandleAndReferenceQuotas(t *testing.T) {
	cfg := impl.Config{MaxWorlds: 2, MaxEntities: 3, MaxHandles: 2, MaxSaveRefs: 2, MaxScan: 16}
	ledger := impl.NewEntityWorldMigration(cfg)
	registerWorld(t, ledger, "world-a")
	registerWorld(t, ledger, "world-b")
	if _, err := ledger.RegisterWorld("world-c"); !errors.Is(err, impl.ErrWorldLimit) {
		t.Fatalf("RegisterWorld past the world capacity = %v, want ErrWorldLimit", err)
	}
	bindEntity(t, ledger, "world-a", "e-1")
	bindEntity(t, ledger, "world-a", "e-2")
	if _, err := ledger.Bind("world-a", "e-3"); !errors.Is(err, impl.ErrHandleLimit) {
		t.Fatalf("Bind past the handle capacity = %v, want ErrHandleLimit", err)
	}
	wider := impl.Config{MaxWorlds: 2, MaxEntities: 2, MaxHandles: 4, MaxSaveRefs: 2, MaxScan: 16}
	if err := ledger.Configure(wider); err != nil {
		t.Fatalf("Configure(%+v): %v", wider, err)
	}
	if _, err := ledger.Bind("world-a", "e-3"); !errors.Is(err, impl.ErrEntityLimit) {
		t.Fatalf("Bind past the entity capacity = %v, want ErrEntityLimit", err)
	}
	saveSlot(t, ledger, "save-1", "e-1")
	saveSlot(t, ledger, "save-2", "e-2")
	if _, err := ledger.SaveRef("save-3", "e-1"); !errors.Is(err, impl.ErrSaveRefLimit) {
		t.Fatalf("SaveRef past the reference capacity = %v, want ErrSaveRefLimit", err)
	}
	stats := ledger.Stats()
	if stats.Worlds != 2 || stats.Binds != 2 || stats.Refs != 2 || stats.Rejected != 4 || stats.Revision != 6 {
		t.Fatalf("Stats() = %+v, want four rejected writes over six accepted ones", stats)
	}
	if got := ledger.Summary(); got != (impl.Summary{Worlds: 2, Entities: 2, Live: 2, Retired: 0, Refs: 2, Epoch: 1, Revision: 6}) {
		t.Fatalf("Summary() = %+v, want two live entities and two references", got)
	}
	if got := ledger.Config(); got != wider {
		t.Fatalf("Config() = %+v, want %+v", got, wider)
	}
	if err := ledger.Validate(); err != nil {
		t.Fatalf("Validate(): %v", err)
	}
}

func TestMigrationScanBudget(t *testing.T) {
	cfg := impl.Config{MaxWorlds: 3, MaxEntities: 4, MaxHandles: 8, MaxSaveRefs: 4, MaxScan: 4}
	ledger := impl.NewEntityWorldMigration(cfg)
	registerWorld(t, ledger, "world-a")
	registerWorld(t, ledger, "world-b")
	bindEntity(t, ledger, "world-a", "e-1")
	bindEntity(t, ledger, "world-a", "e-2")
	receipt := migrateEntity(t, ledger, "e-1", "world-b")
	view, err := ledger.BeginMigrate("e-2", "world-b")
	if err != nil {
		t.Fatalf("BeginMigrate(e-2, world-b): %v", err)
	}
	checkMigrationScan(t, view.Scanned, cfg.MaxScan)
	aborted, err := ledger.AbortMigrate("e-2")
	if err != nil {
		t.Fatalf("AbortMigrate(e-2): %v", err)
	}
	if aborted.Scanned < 1 || aborted.Scanned > cfg.MaxScan {
		t.Fatalf("AbortMigrate inspected %d entries, want within %d", aborted.Scanned, cfg.MaxScan)
	}
	saveSlot(t, ledger, "save-1", "e-2")
	load, err := ledger.LoadRef("save-1")
	if err != nil {
		t.Fatalf("LoadRef(save-1): %v", err)
	}
	checkMigrationScan(t, load.Scanned, cfg.MaxScan)
	report, err := ledger.Compact(2)
	if err != nil {
		t.Fatalf("Compact(2): %v", err)
	}
	checkMigrationScan(t, report.Scanned, cfg.MaxScan)
	if got := ledger.Stats().Scanned; got != report.Scanned {
		t.Fatalf("Stats().Scanned = %d, want the last operation's %d", got, report.Scanned)
	}
	if receipt.Scanned > cfg.MaxScan || view.Scanned > cfg.MaxScan {
		t.Fatalf("migration scan budget exceeded: migrate %d, begin %d, limit %d", receipt.Scanned, view.Scanned, cfg.MaxScan)
	}
	if got := ledger.Generation(); got != 9 {
		t.Fatalf("Generation() = %d, want 9", got)
	}
	if err := ledger.Validate(); err != nil {
		t.Fatalf("Validate(): %v", err)
	}
}

func TestSnapshotRestoreRoundTrip(t *testing.T) {
	source := newMigration(t)
	registerWorld(t, source, "world-a")
	registerWorld(t, source, "world-b")
	bindEntity(t, source, "world-a", "e-1")
	bindEntity(t, source, "world-b", "e-2")
	saveSlot(t, source, "save-1", "e-1")
	saveSlot(t, source, "save-2", "e-2")
	data, err := source.Snapshot()
	if err != nil {
		t.Fatalf("Snapshot: %v", err)
	}
	if len(data) < 2 {
		t.Fatalf("Snapshot returned %d bytes, want a complete payload", len(data))
	}
	fresh := impl.NewEntityWorldMigration(impl.Config{MaxWorlds: 6, MaxEntities: 10, MaxHandles: 20, MaxSaveRefs: 8, MaxScan: 24})
	if err := fresh.Restore(data); err != nil {
		t.Fatalf("Restore: %v", err)
	}
	if got := fresh.Config(); got != testMigrationConfig() {
		t.Fatalf("Config() after restore = %+v, want the snapshot bounds", got)
	}
	if got := fresh.Generation(); got != 6 {
		t.Fatalf("Generation() after restore = %d, want 6", got)
	}
	if view, ok := fresh.Entity("e-1"); !ok || view != (impl.EntityView{Entity: "e-1", World: "world-a", Handle: "h-1", HandleGeneration: 2, Epoch: 1, Revision: 3}) {
		t.Fatalf("Entity(e-1) after restore = %+v/%v, want the first binding", view, ok)
	}
	if view, ok := fresh.Entity("e-2"); !ok || view != (impl.EntityView{Entity: "e-2", World: "world-b", Handle: "h-2", HandleGeneration: 2, Epoch: 1, Revision: 4}) {
		t.Fatalf("Entity(e-2) after restore = %+v/%v, want the second binding", view, ok)
	}
	wantMigrationStrings(t, "Refs() after restore", fresh.Refs(), []string{"save-1", "save-2"})
	if view, ok := fresh.Ref("save-1"); !ok || view != (impl.SaveRefView{Slot: "save-1", Entity: "e-1", World: "world-a", Handle: "h-1", Generation: 2, Epoch: 1, Revision: 5}) {
		t.Fatalf("Ref(save-1) after restore = %+v/%v, want the written reference", view, ok)
	}
	report, err := fresh.LoadRef("save-1")
	if err != nil {
		t.Fatalf("LoadRef after restore: %v", err)
	}
	if report.Rebound || report.Handle != "h-1" || report.World != "world-a" {
		t.Fatalf("LoadRef after restore = %+v, want the unchanged binding", report)
	}
	if got := fresh.Summary(); got != (impl.Summary{Worlds: 2, Entities: 2, Live: 2, Retired: 0, Refs: 2, Epoch: 1, Revision: 6}) {
		t.Fatalf("Summary() after restore = %+v, want two references", got)
	}
	stats := fresh.Stats()
	if stats.Restores != 1 || stats.Binds != 2 || stats.Refs != 2 || stats.Revision != 6 {
		t.Fatalf("Stats() after restore = %+v, want the snapshot counters plus one restore", stats)
	}
	update := saveSlot(t, fresh, "save-3", "e-1")
	if update.Revision != 7 {
		t.Fatalf("SaveRef after restore = %+v, want revision 7", update)
	}
	if err := fresh.Validate(); err != nil {
		t.Fatalf("Validate(): %v", err)
	}
}

func TestSnapshotRestoreRejectsMalformedPayloads(t *testing.T) {
	source := newMigration(t)
	registerWorld(t, source, "world-a")
	bindEntity(t, source, "world-a", "e-1")
	saveSlot(t, source, "save-1", "e-1")
	data, err := source.Snapshot()
	if err != nil {
		t.Fatalf("Snapshot: %v", err)
	}
	fresh := impl.NewEntityWorldMigration(testMigrationConfig())
	if err := fresh.Restore(data); err != nil {
		t.Fatalf("Restore: %v", err)
	}
	for i, payload := range [][]byte{nil, []byte("not-a-migration-snapshot"), data[:len(data)/2]} {
		if err := fresh.Restore(payload); !errors.Is(err, impl.ErrSnapshot) {
			t.Fatalf("Restore(payload %d, %d bytes) = %v, want ErrSnapshot", i, len(payload), err)
		}
		if view, ok := fresh.Entity("e-1"); !ok || view.World != "world-a" || view.Handle != "h-1" || view.Epoch != 1 {
			t.Fatalf("Entity(e-1) after rejected payload %d = %+v/%v, want it unchanged", i, view, ok)
		}
		if view, ok := fresh.Ref("save-1"); !ok || view.Handle != "h-1" || view.Generation != 2 {
			t.Fatalf("Ref(save-1) after rejected payload %d = %+v/%v, want it unchanged", i, view, ok)
		}
	}
	if got := fresh.Stats().Restores; got != 1 {
		t.Fatalf("Stats().Restores = %d, want rejected payloads to leave it at 1", got)
	}
	if got := fresh.Generation(); got != 3 {
		t.Fatalf("Generation() = %d, want rejected payloads to leave it at 3", got)
	}
	if view := saveSlot(t, fresh, "save-2", "e-1"); view.Revision != 4 {
		t.Fatalf("SaveRef after rejected payloads = %+v, want revision 4", view)
	}
	if err := fresh.Validate(); err != nil {
		t.Fatalf("Validate(): %v", err)
	}
}

func TestParallelBindsOnDistinctEntities(t *testing.T) {
	ledger := newMigration(t)
	registerWorld(t, ledger, "world-a")
	const workers = 4
	var wg sync.WaitGroup
	failures := make(chan error, workers)
	for i := 0; i < workers; i++ {
		wg.Add(1)
		go func(index int) {
			defer wg.Done()
			if _, err := ledger.Bind("world-a", fmt.Sprintf("e-%d", index)); err != nil {
				failures <- err
			}
		}(i)
	}
	wg.Wait()
	close(failures)
	for err := range failures {
		t.Fatalf("Bind: %v", err)
	}
	if got := ledger.EntityCount(); got != workers {
		t.Fatalf("EntityCount() = %d, want %d", got, workers)
	}
	if view, ok := ledger.World("world-a"); !ok || view.Entities != workers || view.Handles != workers || view.Generation != 5 || view.Revision != 5 {
		t.Fatalf("World(world-a) = %+v/%v, want four parallel bindings", view, ok)
	}
	want := []string{"e-0", "e-1", "e-2", "e-3"}
	wantMigrationStrings(t, "Bindings(world-a)", ledger.Bindings("world-a"), want)
	for _, entity := range want {
		view, ok := ledger.Entity(entity)
		if !ok || view.World != "world-a" || view.Handle == "" || view.Epoch != 1 {
			t.Fatalf("Entity(%s) = %+v/%v, want a live binding", entity, view, ok)
		}
	}
	stats := ledger.Stats()
	if stats.Binds != workers || stats.Rejected != 0 || stats.Revision != 5 {
		t.Fatalf("Stats() = %+v, want four parallel bindings", stats)
	}
	if err := ledger.Validate(); err != nil {
		t.Fatalf("Validate(): %v", err)
	}
}
