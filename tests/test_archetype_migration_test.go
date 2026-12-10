package task

import (
	"errors"
	"reflect"
	"slices"
	"sync"
	"testing"

	impl "gsb/batch68-go-game-archetype-migration"
)

func testArchetypeConfig() impl.Config {
	return impl.Config{
		MaxArchetypes: 6,
		MaxEntities:   6,
		MaxComponents: 4,
		MaxMigrations: 3,
		MaxScan:       32,
	}
}

func newMigration(t *testing.T) *impl.ArchetypeMigration {
	t.Helper()
	return impl.NewArchetypeMigration(testArchetypeConfig())
}

func registerArchetype(t *testing.T, ledger *impl.ArchetypeMigration, archetype string, components ...string) impl.ArchetypeView {
	t.Helper()
	view, err := ledger.RegisterArchetype(archetype, components...)
	if err != nil {
		t.Fatalf("RegisterArchetype(%s, %v): %v", archetype, components, err)
	}
	return view
}

func spawnEntity(t *testing.T, ledger *impl.ArchetypeMigration, entity, archetype string) impl.EntityView {
	t.Helper()
	view, err := ledger.Spawn(entity, archetype)
	if err != nil {
		t.Fatalf("Spawn(%s, %s): %v", entity, archetype, err)
	}
	return view
}

func addComponent(t *testing.T, ledger *impl.ArchetypeMigration, entity, component string) impl.EntityView {
	t.Helper()
	view, err := ledger.AddComponent(entity, component)
	if err != nil {
		t.Fatalf("AddComponent(%s, %s): %v", entity, component, err)
	}
	return view
}

func removeComponent(t *testing.T, ledger *impl.ArchetypeMigration, entity, component string) impl.EntityView {
	t.Helper()
	view, err := ledger.RemoveComponent(entity, component)
	if err != nil {
		t.Fatalf("RemoveComponent(%s, %s): %v", entity, component, err)
	}
	return view
}

func beginMigration(t *testing.T, ledger *impl.ArchetypeMigration, entity, target string) impl.MigrationPlan {
	t.Helper()
	plan, err := ledger.BeginMigrate(entity, target)
	if err != nil {
		t.Fatalf("BeginMigrate(%s, %s): %v", entity, target, err)
	}
	checkArchetypeScan(t, plan.Scanned, ledger.Config().MaxScan)
	return plan
}

func commitMigration(t *testing.T, ledger *impl.ArchetypeMigration, id, sourceGeneration uint64) impl.MigrateReceipt {
	t.Helper()
	receipt, err := ledger.CommitMigrate(id, sourceGeneration)
	if err != nil {
		t.Fatalf("CommitMigrate(%d, %d): %v", id, sourceGeneration, err)
	}
	checkArchetypeScan(t, receipt.Scanned, ledger.Config().MaxScan)
	return receipt
}

func compactArchetype(t *testing.T, ledger *impl.ArchetypeMigration, archetype string) impl.CompactReport {
	t.Helper()
	report, err := ledger.Compact(archetype)
	if err != nil {
		t.Fatalf("Compact(%s): %v", archetype, err)
	}
	checkArchetypeScan(t, report.Scanned, ledger.Config().MaxScan)
	return report
}

func checkArchetypeScan(t *testing.T, scanned, max int) {
	t.Helper()
	if scanned < 1 || scanned > max {
		t.Fatalf("operation scanned %d column slots, want between 1 and %d", scanned, max)
	}
}

func wantArchetypeStrings(t *testing.T, what string, got, want []string) {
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

func TestNewMigrationReportsEmptyState(t *testing.T) {
	ledger := impl.NewArchetypeMigration(testArchetypeConfig())
	if got := ledger.Config(); got != testArchetypeConfig() {
		t.Fatalf("Config() = %+v, want %+v", got, testArchetypeConfig())
	}
	if got := ledger.Generation(); got != 0 {
		t.Fatalf("Generation() = %d, want 0", got)
	}
	if got := ledger.ArchetypeCount(); got != 0 {
		t.Fatalf("ArchetypeCount() = %d, want 0", got)
	}
	if got := ledger.Archetypes(); len(got) != 0 {
		t.Fatalf("Archetypes() = %v, want none", got)
	}
	if got := ledger.EntityCount(); got != 0 {
		t.Fatalf("EntityCount() = %d, want 0", got)
	}
	if got := ledger.Entities(); len(got) != 0 {
		t.Fatalf("Entities() = %v, want none", got)
	}
	if got := ledger.ComponentSet("a"); len(got) != 0 {
		t.Fatalf("ComponentSet(a) = %v, want none", got)
	}
	if got := ledger.Column("a"); len(got) != 0 {
		t.Fatalf("Column(a) = %v, want none", got)
	}
	if got := ledger.ColumnCount("a"); got != 0 {
		t.Fatalf("ColumnCount(a) = %d, want 0", got)
	}
	if view, ok := ledger.Archetype("a"); ok || view.Archetype != "" {
		t.Fatalf("Archetype(a) = %+v/%v, want none", view, ok)
	}
	if view, ok := ledger.Entity("e-1"); ok || view.Entity != "" {
		t.Fatalf("Entity(e-1) = %+v/%v, want none", view, ok)
	}
	if view, ok := ledger.Handle(1); ok || view.Entity != "" {
		t.Fatalf("Handle(1) = %+v/%v, want none", view, ok)
	}
	if got := ledger.PendingMigrations(); len(got) != 0 {
		t.Fatalf("PendingMigrations() = %+v, want none", got)
	}
	if got := ledger.Summary(); got != (impl.Summary{}) {
		t.Fatalf("Summary() = %+v, want zero shape", got)
	}
	if got := ledger.Stats(); got != (impl.Stats{}) {
		t.Fatalf("Stats() = %+v, want zero counters", got)
	}
	if got := ledger.LastSpawn(); !reflect.DeepEqual(got, impl.EntityView{}) {
		t.Fatalf("LastSpawn() = %+v, want zero", got)
	}
	if got := ledger.LastMigrate(); got != (impl.MigrateReceipt{}) {
		t.Fatalf("LastMigrate() = %+v, want zero", got)
	}
	if got := ledger.LastCompact(); got != (impl.CompactReport{}) {
		t.Fatalf("LastCompact() = %+v, want zero", got)
	}
	if err := ledger.Validate(); err != nil {
		t.Fatalf("Validate() on an empty ledger: %v", err)
	}
}

func TestConfigureWidensArchetypeBudget(t *testing.T) {
	ledger := newMigration(t)
	wide := impl.Config{
		MaxArchetypes: 10,
		MaxEntities:   10,
		MaxComponents: 5,
		MaxMigrations: 5,
		MaxScan:       40,
	}
	if err := ledger.Configure(wide); err != nil {
		t.Fatalf("Configure(%+v): %v", wide, err)
	}
	if got := ledger.Config(); got != wide {
		t.Fatalf("Config() = %+v, want %+v", got, wide)
	}
	if got := ledger.Generation(); got != 0 {
		t.Fatalf("Generation() after a configure = %d, want 0", got)
	}
	if got := registerArchetype(t, ledger, "root"); !reflect.DeepEqual(got, impl.ArchetypeView{Archetype: "root", Generation: 1, Revision: 1}) {
		t.Fatalf("RegisterArchetype(root) = %+v, want an empty set at generation 1", got)
	}
	if got := registerArchetype(t, ledger, "mover", "vel", "pos"); !slices.Equal(got.Components, []string{"pos", "vel"}) || got.Generation != 1 || got.Revision != 2 {
		t.Fatalf("RegisterArchetype(mover) = %+v, want sorted components", got)
	}
	if got := spawnEntity(t, ledger, "e-1", "root"); !reflect.DeepEqual(got, impl.EntityView{Entity: "e-1", Archetype: "root", Handle: 1, Generation: 1, Revision: 3}) {
		t.Fatalf("Spawn(e-1, root) = %+v, want the first handle at revision 3", got)
	}
	if view, ok := ledger.Archetype("root"); !ok || view.Entities != 1 || view.Generation != 2 || view.Revision != 3 {
		t.Fatalf("Archetype(root) = %+v/%v, want one entity at layout generation 2", view, ok)
	}
	if got := ledger.Summary(); got != (impl.Summary{Archetypes: 2, Entities: 1, Components: 2, Revision: 3}) {
		t.Fatalf("Summary() = %+v, want two archetypes over one entity", got)
	}
	stats := ledger.Stats()
	if stats.Registers != 2 || stats.Spawns != 1 || stats.Archetypes != 2 || stats.Entities != 1 || stats.Revision != 3 {
		t.Fatalf("Stats() = %+v, want two registrations over one spawn", stats)
	}
	if err := ledger.Validate(); err != nil {
		t.Fatalf("Validate(): %v", err)
	}
}

func TestConfigureRejectsInvalidBounds(t *testing.T) {
	ledger := newMigration(t)
	registerArchetype(t, ledger, "a")
	spawnEntity(t, ledger, "e-1", "a")
	zeroArchetypes := testArchetypeConfig()
	zeroArchetypes.MaxArchetypes = 0
	if err := ledger.Configure(zeroArchetypes); !errors.Is(err, impl.ErrConfig) {
		t.Fatalf("Configure without an archetype budget = %v, want ErrConfig", err)
	}
	zeroEntities := testArchetypeConfig()
	zeroEntities.MaxEntities = 0
	if err := ledger.Configure(zeroEntities); !errors.Is(err, impl.ErrConfig) {
		t.Fatalf("Configure without an entity budget = %v, want ErrConfig", err)
	}
	zeroComponents := testArchetypeConfig()
	zeroComponents.MaxComponents = 0
	if err := ledger.Configure(zeroComponents); !errors.Is(err, impl.ErrConfig) {
		t.Fatalf("Configure without a component budget = %v, want ErrConfig", err)
	}
	zeroMigrations := testArchetypeConfig()
	zeroMigrations.MaxMigrations = 0
	if err := ledger.Configure(zeroMigrations); !errors.Is(err, impl.ErrConfig) {
		t.Fatalf("Configure without a migration budget = %v, want ErrConfig", err)
	}
	negativeScan := testArchetypeConfig()
	negativeScan.MaxScan = -1
	if err := ledger.Configure(negativeScan); !errors.Is(err, impl.ErrConfig) {
		t.Fatalf("Configure with a negative scan budget = %v, want ErrConfig", err)
	}
	if err := ledger.Configure(impl.Config{}); !errors.Is(err, impl.ErrConfig) {
		t.Fatalf("Configure with zero bounds = %v, want ErrConfig", err)
	}
	if got := ledger.Config(); got != testArchetypeConfig() {
		t.Fatalf("Config() after rejected configures = %+v, want %+v", got, testArchetypeConfig())
	}
	if got := ledger.Generation(); got != 2 {
		t.Fatalf("Generation() = %d, want rejected configures to leave it at 2", got)
	}
	if got := ledger.Summary(); got != (impl.Summary{Archetypes: 1, Entities: 1, Revision: 2}) {
		t.Fatalf("Summary() = %+v, want the held entity unchanged", got)
	}
	if got := ledger.Stats().Rejected; got != 6 {
		t.Fatalf("Stats().Rejected = %d, want 6", got)
	}
	if err := ledger.Validate(); err != nil {
		t.Fatalf("Validate(): %v", err)
	}
}

func TestAddComponentMovesEntity(t *testing.T) {
	ledger := newMigration(t)
	registerArchetype(t, ledger, "root")
	registerArchetype(t, ledger, "pos", "pos")
	registerArchetype(t, ledger, "mover", "pos", "vel")
	spawnEntity(t, ledger, "e-1", "root")
	first := addComponent(t, ledger, "e-1", "pos")
	if !reflect.DeepEqual(first, impl.EntityView{Entity: "e-1", Archetype: "pos", Components: []string{"pos"}, Handle: 2, Generation: 2, Revision: 5}) {
		t.Fatalf("AddComponent(e-1, pos) = %+v, want the second handle at revision 5", first)
	}
	second := addComponent(t, ledger, "e-1", "vel")
	if !reflect.DeepEqual(second, impl.EntityView{Entity: "e-1", Archetype: "mover", Components: []string{"pos", "vel"}, Handle: 3, Generation: 3, Revision: 6}) {
		t.Fatalf("AddComponent(e-1, vel) = %+v, want the third handle at revision 6", second)
	}
	wantArchetypeStrings(t, "Column(root)", ledger.Column("root"), nil)
	wantArchetypeStrings(t, "Column(pos)", ledger.Column("pos"), nil)
	wantArchetypeStrings(t, "Column(mover)", ledger.Column("mover"), []string{"e-1"})
	if got := ledger.ColumnCount("mover"); got != 1 {
		t.Fatalf("ColumnCount(mover) = %d, want 1", got)
	}
	if view, ok := ledger.Handle(1); ok || view.Entity != "" {
		t.Fatalf("Handle(1) = %+v/%v, want the retired handle gone", view, ok)
	}
	if view, ok := ledger.Handle(3); !ok || view.Entity != "e-1" || view.Archetype != "mover" {
		t.Fatalf("Handle(3) = %+v/%v, want the current handle", view, ok)
	}
	if got := ledger.Summary(); got != (impl.Summary{Archetypes: 3, Entities: 1, Components: 3, Revision: 6}) {
		t.Fatalf("Summary() = %+v, want three archetypes over one entity", got)
	}
	if got := ledger.Stats().Adds; got != 2 {
		t.Fatalf("Stats().Adds = %d, want 2", got)
	}
	if err := ledger.Validate(); err != nil {
		t.Fatalf("Validate(): %v", err)
	}
}

func TestCommitMigrationMovesEntity(t *testing.T) {
	ledger := newMigration(t)
	registerArchetype(t, ledger, "a", "pos", "vel")
	registerArchetype(t, ledger, "b", "pos", "vel", "hp")
	spawnEntity(t, ledger, "e-1", "a")
	plan := beginMigration(t, ledger, "e-1", "b")
	if plan.ID != 1 || plan.Entity != "e-1" || plan.From != "a" || plan.To != "b" || plan.SourceGeneration != 2 || plan.TargetGeneration != 1 {
		t.Fatalf("BeginMigrate(e-1, b) = %+v, want the two layout generations", plan)
	}
	receipt := commitMigration(t, ledger, plan.ID, plan.SourceGeneration)
	if receipt.ID != 1 || receipt.Entity != "e-1" || receipt.From != "a" || receipt.To != "b" || receipt.Entities != 1 || receipt.Revision != 4 {
		t.Fatalf("CommitMigrate(1, 2) = %+v, want the entity moved at revision 4", receipt)
	}
	if view, ok := ledger.Entity("e-1"); !ok || view.Archetype != "b" || !slices.Equal(view.Components, []string{"hp", "pos", "vel"}) {
		t.Fatalf("Entity(e-1) = %+v/%v, want the entity in b", view, ok)
	}
	wantArchetypeStrings(t, "Column(b)", ledger.Column("b"), []string{"e-1"})
	if got := ledger.PendingMigrations(); len(got) != 0 {
		t.Fatalf("PendingMigrations() = %+v, want none", got)
	}
	if got := ledger.Summary(); got != (impl.Summary{Archetypes: 2, Entities: 1, Components: 5, Revision: 4}) {
		t.Fatalf("Summary() = %+v, want two archetypes over one entity", got)
	}
	if got := ledger.LastMigrate(); got != receipt {
		t.Fatalf("LastMigrate() = %+v, want %+v", got, receipt)
	}
}

func TestRemoveComponentMovesEntity(t *testing.T) {
	ledger := newMigration(t)
	registerArchetype(t, ledger, "a", "pos", "vel")
	registerArchetype(t, ledger, "b", "vel")
	spawnEntity(t, ledger, "e-1", "a")
	view := removeComponent(t, ledger, "e-1", "pos")
	if !reflect.DeepEqual(view, impl.EntityView{Entity: "e-1", Archetype: "b", Components: []string{"vel"}, Handle: 2, Generation: 2, Revision: 4}) {
		t.Fatalf("RemoveComponent(e-1, pos) = %+v, want the entity moved to b", view)
	}
	wantArchetypeStrings(t, "Column(a)", ledger.Column("a"), nil)
	wantArchetypeStrings(t, "Column(b)", ledger.Column("b"), []string{"e-1"})
	if got := ledger.Stats().Removes; got != 1 {
		t.Fatalf("Stats().Removes = %d, want 1", got)
	}
	if err := ledger.Validate(); err != nil {
		t.Fatalf("Validate(): %v", err)
	}
}

func TestAbortMigrationKeepsEntity(t *testing.T) {
	ledger := newMigration(t)
	registerArchetype(t, ledger, "a")
	registerArchetype(t, ledger, "b", "pos")
	spawnEntity(t, ledger, "e-1", "a")
	plan := beginMigration(t, ledger, "e-1", "b")
	if err := ledger.AbortMigrate(plan.ID); err != nil {
		t.Fatalf("AbortMigrate(%d): %v", plan.ID, err)
	}
	if got := ledger.PendingMigrations(); len(got) != 0 {
		t.Fatalf("PendingMigrations() after the abort = %+v, want none", got)
	}
	if view, ok := ledger.Entity("e-1"); !ok || !reflect.DeepEqual(view, impl.EntityView{Entity: "e-1", Archetype: "a", Handle: 1, Generation: 1, Revision: 3}) {
		t.Fatalf("Entity(e-1) after the abort = %+v/%v, want it left in a", view, ok)
	}
	retry := beginMigration(t, ledger, "e-1", "b")
	if retry.ID != 2 || retry.SourceGeneration != 2 {
		t.Fatalf("BeginMigrate(e-1, b) again = %+v, want a fresh plan", retry)
	}
	receipt := commitMigration(t, ledger, retry.ID, retry.SourceGeneration)
	if receipt.ID != 2 || receipt.From != "a" || receipt.To != "b" || receipt.Revision != 4 {
		t.Fatalf("CommitMigrate(2, 2) = %+v, want the retry committed at revision 4", receipt)
	}
	stats := ledger.Stats()
	if stats.Commits != 1 || stats.Aborts != 1 || stats.Revision != 4 {
		t.Fatalf("Stats() = %+v, want one commit and one abort", stats)
	}
}

func TestRejectUnknownAndDuplicateEntities(t *testing.T) {
	ledger := newMigration(t)
	if _, err := ledger.RegisterArchetype(""); !errors.Is(err, impl.ErrArgument) {
		t.Fatalf("RegisterArchetype with an empty identifier = %v, want ErrArgument", err)
	}
	registerArchetype(t, ledger, "a")
	if _, err := ledger.RegisterArchetype("a"); !errors.Is(err, impl.ErrDuplicateArchetype) {
		t.Fatalf("repeated RegisterArchetype = %v, want ErrDuplicateArchetype", err)
	}
	if _, err := ledger.Spawn("", "a"); !errors.Is(err, impl.ErrArgument) {
		t.Fatalf("Spawn with an empty identifier = %v, want ErrArgument", err)
	}
	if _, err := ledger.Spawn("e-1", "ghost"); !errors.Is(err, impl.ErrUnknownArchetype) {
		t.Fatalf("Spawn into an unknown archetype = %v, want ErrUnknownArchetype", err)
	}
	spawnEntity(t, ledger, "e-1", "a")
	if _, err := ledger.Spawn("e-1", "a"); !errors.Is(err, impl.ErrDuplicateEntity) {
		t.Fatalf("repeated Spawn = %v, want ErrDuplicateEntity", err)
	}
	if _, err := ledger.AddComponent("ghost", "pos"); !errors.Is(err, impl.ErrUnknownEntity) {
		t.Fatalf("AddComponent for an unknown entity = %v, want ErrUnknownEntity", err)
	}
	if _, err := ledger.AddComponent("e-1", ""); !errors.Is(err, impl.ErrArgument) {
		t.Fatalf("AddComponent with an empty component = %v, want ErrArgument", err)
	}
	if _, err := ledger.AddComponent("e-1", "hp"); !errors.Is(err, impl.ErrTargetNotFound) {
		t.Fatalf("AddComponent without a target archetype = %v, want ErrTargetNotFound", err)
	}
	if _, err := ledger.RemoveComponent("e-1", "hp"); !errors.Is(err, impl.ErrUnknownComponent) {
		t.Fatalf("RemoveComponent without the component = %v, want ErrUnknownComponent", err)
	}
	if _, err := ledger.BeginMigrate("ghost", "a"); !errors.Is(err, impl.ErrUnknownEntity) {
		t.Fatalf("BeginMigrate for an unknown entity = %v, want ErrUnknownEntity", err)
	}
	if _, err := ledger.BeginMigrate("e-1", "a"); !errors.Is(err, impl.ErrMigrateSame) {
		t.Fatalf("BeginMigrate into the current archetype = %v, want ErrMigrateSame", err)
	}
	if _, err := ledger.BeginMigrate("e-1", "ghost"); !errors.Is(err, impl.ErrUnknownArchetype) {
		t.Fatalf("BeginMigrate into an unknown archetype = %v, want ErrUnknownArchetype", err)
	}
	if _, err := ledger.CommitMigrate(99, 1); !errors.Is(err, impl.ErrUnknownPlan) {
		t.Fatalf("CommitMigrate for an unknown plan = %v, want ErrUnknownPlan", err)
	}
	if err := ledger.AbortMigrate(99); !errors.Is(err, impl.ErrUnknownPlan) {
		t.Fatalf("AbortMigrate for an unknown plan = %v, want ErrUnknownPlan", err)
	}
	if got := ledger.Summary(); got != (impl.Summary{Archetypes: 1, Entities: 1, Revision: 2}) {
		t.Fatalf("Summary() = %+v, want the held entity unchanged", got)
	}
	if got := ledger.Stats().Rejected; got != 14 {
		t.Fatalf("Stats().Rejected = %d, want 14", got)
	}
	if err := ledger.Validate(); err != nil {
		t.Fatalf("Validate(): %v", err)
	}
}

func TestRejectMigrationInWrongState(t *testing.T) {
	ledger := newMigration(t)
	registerArchetype(t, ledger, "a")
	registerArchetype(t, ledger, "b", "pos")
	spawnEntity(t, ledger, "e-1", "a")
	plan := beginMigration(t, ledger, "e-1", "b")
	if _, err := ledger.BeginMigrate("e-1", "b"); !errors.Is(err, impl.ErrPlanActive) {
		t.Fatalf("second BeginMigrate = %v, want ErrPlanActive", err)
	}
	if _, err := ledger.CommitMigrate(plan.ID, plan.SourceGeneration+1); !errors.Is(err, impl.ErrStaleGeneration) {
		t.Fatalf("CommitMigrate under a wrong source generation = %v, want ErrStaleGeneration", err)
	}
	if _, err := ledger.CommitMigrate(99, plan.SourceGeneration); !errors.Is(err, impl.ErrUnknownPlan) {
		t.Fatalf("CommitMigrate for an unknown plan = %v, want ErrUnknownPlan", err)
	}
	commitMigration(t, ledger, plan.ID, plan.SourceGeneration)
	if err := ledger.AbortMigrate(plan.ID); !errors.Is(err, impl.ErrUnknownPlan) {
		t.Fatalf("AbortMigrate after the commit = %v, want ErrUnknownPlan", err)
	}
	if view, ok := ledger.Entity("e-1"); !ok || view.Archetype != "b" || view.Revision != 4 {
		t.Fatalf("Entity(e-1) = %+v/%v, want the committed migration", view, ok)
	}
	if got := ledger.Stats().Rejected; got != 4 {
		t.Fatalf("Stats().Rejected = %d, want 4", got)
	}
}

func TestArchetypeAndEntityQuota(t *testing.T) {
	cfg := impl.Config{
		MaxArchetypes: 2,
		MaxEntities:   2,
		MaxComponents: 2,
		MaxMigrations: 2,
		MaxScan:       16,
	}
	ledger := impl.NewArchetypeMigration(cfg)
	if _, err := ledger.RegisterArchetype("wide", "c1", "c2", "c3"); !errors.Is(err, impl.ErrComponentLimit) {
		t.Fatalf("RegisterArchetype past the component cap = %v, want ErrComponentLimit", err)
	}
	registerArchetype(t, ledger, "a")
	registerArchetype(t, ledger, "b", "pos")
	if _, err := ledger.RegisterArchetype("c"); !errors.Is(err, impl.ErrArchetypeLimit) {
		t.Fatalf("RegisterArchetype past the archetype cap = %v, want ErrArchetypeLimit", err)
	}
	spawnEntity(t, ledger, "e1", "a")
	spawnEntity(t, ledger, "e2", "a")
	if _, err := ledger.Spawn("e3", "a"); !errors.Is(err, impl.ErrEntityLimit) {
		t.Fatalf("Spawn past the entity cap = %v, want ErrEntityLimit", err)
	}
	if got := ledger.Summary(); got != (impl.Summary{Archetypes: 2, Entities: 2, Components: 1, Revision: 4}) {
		t.Fatalf("Summary() = %+v, want two archetypes over two entities", got)
	}
	if got := ledger.Stats().Rejected; got != 3 {
		t.Fatalf("Stats().Rejected = %d, want 3", got)
	}
	if err := ledger.Validate(); err != nil {
		t.Fatalf("Validate(): %v", err)
	}
}

func TestMigrationAndScanBudget(t *testing.T) {
	cfg := impl.Config{
		MaxArchetypes: 4,
		MaxEntities:   4,
		MaxComponents: 3,
		MaxMigrations: 2,
		MaxScan:       8,
	}
	ledger := impl.NewArchetypeMigration(cfg)
	registerArchetype(t, ledger, "a")
	registerArchetype(t, ledger, "b", "pos")
	registerArchetype(t, ledger, "c", "vel")
	spawnEntity(t, ledger, "e1", "a")
	spawnEntity(t, ledger, "e2", "a")
	spawnEntity(t, ledger, "e3", "a")
	first := beginMigration(t, ledger, "e1", "b")
	second := beginMigration(t, ledger, "e2", "c")
	if _, err := ledger.BeginMigrate("e3", "b"); !errors.Is(err, impl.ErrPlanLimit) {
		t.Fatalf("BeginMigrate past the plan cap = %v, want ErrPlanLimit", err)
	}
	if first.Scanned < 1 || first.Scanned > cfg.MaxScan {
		t.Fatalf("BeginMigrate scanned %d slots, want within %d", first.Scanned, cfg.MaxScan)
	}
	commitMigration(t, ledger, first.ID, first.SourceGeneration)
	if err := ledger.AbortMigrate(second.ID); err != nil {
		t.Fatalf("AbortMigrate(second): %v", err)
	}
	third := beginMigration(t, ledger, "e2", "c")
	commitMigration(t, ledger, third.ID, third.SourceGeneration)
	if got := ledger.Summary(); got != (impl.Summary{Archetypes: 3, Entities: 3, Components: 2, Revision: 8}) {
		t.Fatalf("Summary() = %+v, want three entities over three archetypes", got)
	}
	stats := ledger.Stats()
	if stats.Commits != 2 || stats.Aborts != 1 || stats.Rejected != 1 || stats.Revision != 8 {
		t.Fatalf("Stats() = %+v, want two commits and one abort", stats)
	}
}

func TestSnapshotRoundTripKeepsArchetypeLedger(t *testing.T) {
	source := newMigration(t)
	registerArchetype(t, source, "a")
	registerArchetype(t, source, "b", "pos")
	registerArchetype(t, source, "c", "pos", "vel")
	spawnEntity(t, source, "e-1", "a")
	spawnEntity(t, source, "e-2", "b")
	addComponent(t, source, "e-2", "vel")
	data, err := source.Snapshot()
	if err != nil {
		t.Fatalf("Snapshot: %v", err)
	}
	if len(data) < 2 {
		t.Fatalf("Snapshot returned %d bytes, want a complete payload", len(data))
	}
	fresh := impl.NewArchetypeMigration(impl.Config{
		MaxArchetypes: 10,
		MaxEntities:   10,
		MaxComponents: 5,
		MaxMigrations: 5,
		MaxScan:       40,
	})
	if err := fresh.Restore(data); err != nil {
		t.Fatalf("Restore: %v", err)
	}
	if got := fresh.Config(); got != testArchetypeConfig() {
		t.Fatalf("Config() after restore = %+v, want the snapshot bounds", got)
	}
	if got := fresh.Generation(); got != 6 {
		t.Fatalf("Generation() after restore = %d, want 6", got)
	}
	if view, ok := fresh.Entity("e-1"); !ok || !reflect.DeepEqual(view, impl.EntityView{Entity: "e-1", Archetype: "a", Handle: 1, Generation: 1, Revision: 4}) {
		t.Fatalf("Entity(e-1) after restore = %+v/%v, want its first handle", view, ok)
	}
	if view, ok := fresh.Entity("e-2"); !ok || !reflect.DeepEqual(view, impl.EntityView{Entity: "e-2", Archetype: "c", Components: []string{"pos", "vel"}, Handle: 3, Generation: 2, Revision: 6}) {
		t.Fatalf("Entity(e-2) after restore = %+v/%v, want the moved entity", view, ok)
	}
	wantArchetypeStrings(t, "Column(a) after restore", fresh.Column("a"), []string{"e-1"})
	wantArchetypeStrings(t, "Column(b) after restore", fresh.Column("b"), nil)
	wantArchetypeStrings(t, "Column(c) after restore", fresh.Column("c"), []string{"e-2"})
	if view, ok := fresh.Handle(2); ok || view.Entity != "" {
		t.Fatalf("Handle(2) after restore = %+v/%v, want the retired handle gone", view, ok)
	}
	if view, ok := fresh.Handle(3); !ok || view.Entity != "e-2" {
		t.Fatalf("Handle(3) after restore = %+v/%v, want the current handle", view, ok)
	}
	if got := fresh.Summary(); got != (impl.Summary{Archetypes: 3, Entities: 2, Components: 3, Revision: 6}) {
		t.Fatalf("Summary() after restore = %+v, want three archetypes over two entities", got)
	}
	if got := fresh.Stats().Restores; got != 1 {
		t.Fatalf("Stats().Restores = %d, want 1", got)
	}
	plan := beginMigration(t, fresh, "e-1", "b")
	receipt := commitMigration(t, fresh, plan.ID, plan.SourceGeneration)
	if receipt.Entity != "e-1" || receipt.From != "a" || receipt.To != "b" || receipt.Revision != 7 {
		t.Fatalf("CommitMigrate after restore = %+v, want the entity moved at revision 7", receipt)
	}
	if got := fresh.Summary(); got != (impl.Summary{Archetypes: 3, Entities: 2, Components: 3, Revision: 7}) {
		t.Fatalf("Summary() after the restored migration = %+v, want the move counted", got)
	}
}

func TestRestoreRejectsMalformedPayloads(t *testing.T) {
	source := newMigration(t)
	registerArchetype(t, source, "a")
	registerArchetype(t, source, "b", "pos")
	spawnEntity(t, source, "e-1", "a")
	data, err := source.Snapshot()
	if err != nil {
		t.Fatalf("Snapshot: %v", err)
	}
	fresh := newMigration(t)
	registerArchetype(t, fresh, "x")
	spawnEntity(t, fresh, "y", "x")
	for i, payload := range [][]byte{nil, []byte("not-an-archetype-snapshot"), data[:len(data)/2]} {
		if err := fresh.Restore(payload); !errors.Is(err, impl.ErrSnapshot) {
			t.Fatalf("Restore(payload %d, %d bytes) = %v, want ErrSnapshot", i, len(payload), err)
		}
		if got := fresh.Generation(); got != 2 {
			t.Fatalf("Generation() after rejected payload %d = %d, want 2", i, got)
		}
		if got := fresh.Summary(); got != (impl.Summary{Archetypes: 1, Entities: 1, Revision: 2}) {
			t.Fatalf("Summary() after rejected payload %d = %+v, want the held entity unchanged", i, got)
		}
	}
	if got := fresh.Stats().Restores; got != 0 {
		t.Fatalf("Stats().Restores = %d, want rejected payloads to leave it at 0", got)
	}
	if err := fresh.Validate(); err != nil {
		t.Fatalf("Validate(): %v", err)
	}
}

func TestParallelSpawnsOnDistinctEntities(t *testing.T) {
	ledger := newMigration(t)
	registerArchetype(t, ledger, "a", "pos", "vel")
	entities := []string{"p0", "p1", "p2", "p3", "p4", "p5"}
	var wg sync.WaitGroup
	failures := make(chan error, len(entities))
	for _, entity := range entities {
		wg.Add(1)
		go func(entity string) {
			defer wg.Done()
			if _, err := ledger.Spawn(entity, "a"); err != nil {
				failures <- err
			}
		}(entity)
	}
	wg.Wait()
	close(failures)
	for err := range failures {
		t.Fatalf("spawn: %v", err)
	}
	if got := ledger.EntityCount(); got != 6 {
		t.Fatalf("EntityCount() = %d, want 6", got)
	}
	if got := ledger.ColumnCount("a"); got != 6 {
		t.Fatalf("ColumnCount(a) = %d, want 6", got)
	}
	if got := ledger.Summary(); got != (impl.Summary{Archetypes: 1, Entities: 6, Components: 2, Revision: 7}) {
		t.Fatalf("Summary() = %+v, want six entities in one archetype", got)
	}
	handles := make(map[uint64]struct{}, len(entities))
	for _, entity := range entities {
		view, ok := ledger.Entity(entity)
		if !ok || view.Archetype != "a" || view.Handle == 0 {
			t.Fatalf("Entity(%s) = %+v/%v, want a live entity", entity, view, ok)
		}
		handles[view.Handle] = struct{}{}
	}
	if len(handles) != 6 {
		t.Fatalf("handles = %v, want six distinct handles", handles)
	}
	if got := ledger.Stats().Spawns; got != 6 {
		t.Fatalf("Stats().Spawns = %d, want 6", got)
	}
	if err := ledger.Validate(); err != nil {
		t.Fatalf("Validate(): %v", err)
	}
}

func TestRejectComponentEdges(t *testing.T) {
	ledger := newMigration(t)
	registerArchetype(t, ledger, "root")
	registerArchetype(t, ledger, "withpos", "pos")
	spawnEntity(t, ledger, "e-1", "withpos")
	if _, err := ledger.AddComponent("e-1", "pos"); !errors.Is(err, impl.ErrComponentExists) {
		t.Fatalf("AddComponent for an existing component = %v, want ErrComponentExists", err)
	}
	if _, err := ledger.AddComponent("e-1", "vel"); !errors.Is(err, impl.ErrTargetNotFound) {
		t.Fatalf("AddComponent without the resulting archetype = %v, want ErrTargetNotFound", err)
	}
	view := removeComponent(t, ledger, "e-1", "pos")
	if !reflect.DeepEqual(view, impl.EntityView{Entity: "e-1", Archetype: "root", Handle: 2, Generation: 2, Revision: 4}) {
		t.Fatalf("RemoveComponent(e-1, pos) = %+v, want the entity moved to root", view)
	}
	if _, err := ledger.RemoveComponent("e-1", "pos"); !errors.Is(err, impl.ErrUnknownComponent) {
		t.Fatalf("RemoveComponent without the component = %v, want ErrUnknownComponent", err)
	}
	if _, err := ledger.RemoveComponent("e-1", ""); !errors.Is(err, impl.ErrArgument) {
		t.Fatalf("RemoveComponent with an empty component = %v, want ErrArgument", err)
	}
	wantArchetypeStrings(t, "Column(root)", ledger.Column("root"), []string{"e-1"})
	wantArchetypeStrings(t, "Column(withpos)", ledger.Column("withpos"), nil)
	if got := ledger.Summary(); got != (impl.Summary{Archetypes: 2, Entities: 1, Components: 1, Revision: 4}) {
		t.Fatalf("Summary() = %+v, want the entity under root", got)
	}
	if got := ledger.Stats().Rejected; got != 4 {
		t.Fatalf("Stats().Rejected = %d, want 4", got)
	}
	if err := ledger.Validate(); err != nil {
		t.Fatalf("Validate(): %v", err)
	}
}
