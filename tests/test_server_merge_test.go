package task

import (
	"errors"
	"slices"
	"sync"
	"testing"

	impl "gsb/batch68-go-game-server-merge-remap"
)

func testMergeConfig() impl.Config {
	return impl.Config{
		MaxEntities:   6,
		MaxNamespaces: 3,
		MaxMappings:   8,
		MaxScan:       16,
	}
}

func newMerge(t *testing.T) *impl.ServerMerge {
	t.Helper()
	return impl.NewServerMerge(testMergeConfig())
}

func registerNamespace(t *testing.T, ledger *impl.ServerMerge, namespace string) {
	t.Helper()
	if err := ledger.RegisterNamespace(namespace); err != nil {
		t.Fatalf("RegisterNamespace(%s): %v", namespace, err)
	}
}

func beginPlan(t *testing.T, ledger *impl.ServerMerge, from, to string) impl.PlanView {
	t.Helper()
	plan, err := ledger.Begin(from, to)
	if err != nil {
		t.Fatalf("Begin(%s, %s): %v", from, to, err)
	}
	return plan
}

func stageEntity(t *testing.T, ledger *impl.ServerMerge, namespace, kind, local string) {
	t.Helper()
	if err := ledger.Stage(namespace, kind, local); err != nil {
		t.Fatalf("Stage(%s, %s, %s): %v", namespace, kind, local, err)
	}
}

func applyPlan(t *testing.T, ledger *impl.ServerMerge) impl.MergeReceipt {
	t.Helper()
	receipt, err := ledger.Apply()
	if err != nil {
		t.Fatalf("Apply(): %v", err)
	}
	checkScanned(t, receipt.Scanned, ledger.Config().MaxScan)
	return receipt
}

func renameEntity(t *testing.T, ledger *impl.ServerMerge, kind, name, newName string) impl.RenameReceipt {
	t.Helper()
	receipt, err := ledger.Rename(kind, name, newName)
	if err != nil {
		t.Fatalf("Rename(%s, %s, %s): %v", kind, name, newName, err)
	}
	checkScanned(t, receipt.Scanned, ledger.Config().MaxScan)
	return receipt
}

func checkScanned(t *testing.T, scanned, max int) {
	t.Helper()
	if scanned < 1 || scanned > max {
		t.Fatalf("operation inspected %d entries, want between 1 and %d", scanned, max)
	}
}

func wantStrings(t *testing.T, what string, got, want []string) {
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

func TestNewMergeReportsEmptyLedger(t *testing.T) {
	ledger := impl.NewServerMerge(testMergeConfig())
	if got := ledger.Config(); got != testMergeConfig() {
		t.Fatalf("Config() = %+v, want %+v", got, testMergeConfig())
	}
	if got := ledger.Generation(); got != 0 {
		t.Fatalf("Generation() = %d, want 0", got)
	}
	if got := ledger.NamespaceCount(); got != 0 {
		t.Fatalf("NamespaceCount() = %d, want 0", got)
	}
	wantStrings(t, "Namespaces()", ledger.Namespaces(), nil)
	if view, ok := ledger.Namespace("s-1"); ok || view.Namespace != "" {
		t.Fatalf("Namespace(s-1) = %+v/%v, want no namespace", view, ok)
	}
	if plan, ok := ledger.Plan(); ok || plan.Open {
		t.Fatalf("Plan() = %+v/%v, want no open plan", plan, ok)
	}
	if view, ok := ledger.Resolve("char-1"); ok || view.Name != "" {
		t.Fatalf("Resolve(char-1) = %+v/%v, want no entity", view, ok)
	}
	wantStrings(t, "Entities(character)", ledger.Entities("character"), nil)
	if got := ledger.EntityCount("character"); got != 0 {
		t.Fatalf("EntityCount(character) = %d, want 0", got)
	}
	if view, ok := ledger.Mapping("s-1", "character", "char-1"); ok || view.Unified != "" {
		t.Fatalf("Mapping(s-1, character, char-1) = %+v/%v, want no row", view, ok)
	}
	if got := ledger.Mappings(); len(got) != 0 {
		t.Fatalf("Mappings() = %v, want none", got)
	}
	if got := ledger.Summary(); got != (impl.Summary{}) {
		t.Fatalf("Summary() = %+v, want zero shape", got)
	}
	if got := ledger.Stats(); got != (impl.Stats{}) {
		t.Fatalf("Stats() = %+v, want zero counters", got)
	}
	if got := ledger.LastApply(); got != (impl.MergeReceipt{}) {
		t.Fatalf("LastApply() = %+v, want zero", got)
	}
	if got := ledger.LastRename(); got != (impl.RenameReceipt{}) {
		t.Fatalf("LastRename() = %+v, want zero", got)
	}
	if err := ledger.Validate(); err != nil {
		t.Fatalf("Validate() on an empty ledger: %v", err)
	}
}

func TestConfigureBoundsAndReconfigure(t *testing.T) {
	ledger := newMerge(t)
	registerNamespace(t, ledger, "s-1")
	registerNamespace(t, ledger, "s-2")
	registerNamespace(t, ledger, "s-3")
	beginPlan(t, ledger, "s-1", "s-2")
	stageEntity(t, ledger, "s-1", "character", "char-1")
	stageEntity(t, ledger, "s-2", "character", "char-2")
	applyPlan(t, ledger)
	tightEntities := testMergeConfig()
	tightEntities.MaxEntities = 1
	if err := ledger.Configure(tightEntities); !errors.Is(err, impl.ErrConfig) {
		t.Fatalf("Configure below the entity count = %v, want ErrConfig", err)
	}
	tightMappings := testMergeConfig()
	tightMappings.MaxMappings = 1
	if err := ledger.Configure(tightMappings); !errors.Is(err, impl.ErrConfig) {
		t.Fatalf("Configure below the mapping count = %v, want ErrConfig", err)
	}
	wide := impl.Config{
		MaxEntities:   9,
		MaxNamespaces: 4,
		MaxMappings:   12,
		MaxScan:       24,
	}
	if err := ledger.Configure(wide); err != nil {
		t.Fatalf("Configure(%+v): %v", wide, err)
	}
	if got := ledger.Config(); got != wide {
		t.Fatalf("Config() = %+v, want %+v", got, wide)
	}
	if err := ledger.Configure(impl.Config{}); !errors.Is(err, impl.ErrConfig) {
		t.Fatalf("Configure with zero bounds = %v, want ErrConfig", err)
	}
	if err := ledger.Configure(impl.Config{
		MaxEntities:   9,
		MaxNamespaces: 4,
		MaxMappings:   12,
		MaxScan:       0,
	}); !errors.Is(err, impl.ErrConfig) {
		t.Fatalf("Configure with a zero scan ceiling = %v, want ErrConfig", err)
	}
	if got := ledger.Config(); got != wide {
		t.Fatalf("Config() after rejected configures = %+v, want %+v", got, wide)
	}
	beginPlan(t, ledger, "s-3", "s-1")
	stageEntity(t, ledger, "s-3", "character", "char-3")
	receipt := applyPlan(t, ledger)
	if receipt.Merged != 1 || receipt.Revision != 2 {
		t.Fatalf("Apply after the wider bounds = %+v, want one entity at revision 2", receipt)
	}
	stats := ledger.Stats()
	if stats.Applied != 2 || stats.Rejects != 4 || stats.Entities != 3 || stats.Revision != 2 {
		t.Fatalf("Stats() = %+v, want two merges and four rejections", stats)
	}
	if got := ledger.Generation(); got != 2 {
		t.Fatalf("Generation() = %d, want 2", got)
	}
	if err := ledger.Validate(); err != nil {
		t.Fatalf("Validate(): %v", err)
	}
}

func TestRegisterNamespaceTable(t *testing.T) {
	ledger := newMerge(t)
	registerNamespace(t, ledger, "s-1")
	if err := ledger.RegisterNamespace("s-1"); !errors.Is(err, impl.ErrDuplicateNamespace) {
		t.Fatalf("repeated RegisterNamespace = %v, want ErrDuplicateNamespace", err)
	}
	if err := ledger.RegisterNamespace(""); !errors.Is(err, impl.ErrArgument) {
		t.Fatalf("RegisterNamespace with an empty name = %v, want ErrArgument", err)
	}
	registerNamespace(t, ledger, "s-2")
	registerNamespace(t, ledger, "s-3")
	if err := ledger.RegisterNamespace("s-4"); !errors.Is(err, impl.ErrNamespaceLimit) {
		t.Fatalf("RegisterNamespace past the namespace capacity = %v, want ErrNamespaceLimit", err)
	}
	if got := ledger.NamespaceCount(); got != 3 {
		t.Fatalf("NamespaceCount() = %d, want 3", got)
	}
	wantStrings(t, "Namespaces()", ledger.Namespaces(), []string{"s-1", "s-2", "s-3"})
	if view, ok := ledger.Namespace("s-1"); !ok || view != (impl.NamespaceView{Namespace: "s-1"}) {
		t.Fatalf("Namespace(s-1) = %+v/%v, want an empty registered namespace", view, ok)
	}
	if got := ledger.Generation(); got != 0 {
		t.Fatalf("Generation() = %d, want declarations to leave it at 0", got)
	}
	if got := ledger.Stats().Rejects; got != 3 {
		t.Fatalf("Stats().Rejects = %d, want 3", got)
	}
	if got := ledger.Summary(); got != (impl.Summary{Namespaces: 3}) {
		t.Fatalf("Summary() = %+v, want three namespaces", got)
	}
	if err := ledger.Validate(); err != nil {
		t.Fatalf("Validate(): %v", err)
	}
}

func TestPlanStageApplyMergesNamespaces(t *testing.T) {
	ledger := newMerge(t)
	registerNamespace(t, ledger, "s-1")
	registerNamespace(t, ledger, "s-2")
	plan := beginPlan(t, ledger, "s-1", "s-2")
	if plan != (impl.PlanView{From: "s-1", To: "s-2", Staged: 0, Generation: 0, Open: true}) {
		t.Fatalf("Begin(s-1, s-2) = %+v, want an empty plan at generation 0", plan)
	}
	stageEntity(t, ledger, "s-1", "character", "char-1")
	stageEntity(t, ledger, "s-1", "guild", "guild-1")
	if open, ok := ledger.Plan(); !ok || open.Staged != 2 {
		t.Fatalf("Plan() = %+v/%v, want two staged rows", open, ok)
	}
	if got := ledger.Generation(); got != 0 {
		t.Fatalf("Generation() = %d, want staging to leave it at 0", got)
	}
	receipt := applyPlan(t, ledger)
	if receipt != (impl.MergeReceipt{From: "s-1", To: "s-2", Merged: 2, Renamed: 0, Scanned: receipt.Scanned, Revision: 1}) {
		t.Fatalf("Apply() = %+v, want two entities at revision 1", receipt)
	}
	if plan, ok := ledger.Plan(); ok || plan.Open {
		t.Fatalf("Plan() after the apply = %+v/%v, want it closed", plan, ok)
	}
	if view, ok := ledger.Resolve("char-1"); !ok || view != (impl.EntityView{
		Kind: "character", Name: "char-1", Namespace: "s-1", Unified: "char-1", Renames: 0, Revision: 1,
	}) {
		t.Fatalf("Resolve(char-1) = %+v/%v, want the merged character", view, ok)
	}
	if view, ok := ledger.Resolve("guild-1"); !ok || view.Kind != "guild" || view.Namespace != "s-1" {
		t.Fatalf("Resolve(guild-1) = %+v/%v, want the merged guild", view, ok)
	}
	wantStrings(t, "Entities(character)", ledger.Entities("character"), []string{"char-1"})
	wantStrings(t, "Entities(guild)", ledger.Entities("guild"), []string{"guild-1"})
	wantStrings(t, "Entities(mail)", ledger.Entities("mail"), nil)
	if got := ledger.EntityCount("character"); got != 1 {
		t.Fatalf("EntityCount(character) = %d, want 1", got)
	}
	if got := ledger.Summary(); got != (impl.Summary{
		Namespaces: 2, Entities: 2, Staged: 0, Mappings: 2, Renames: 0, Revision: 1,
	}) {
		t.Fatalf("Summary() = %+v, want two entities over two mappings", got)
	}
	if got := ledger.Stats().Applied; got != 1 {
		t.Fatalf("Stats().Applied = %d, want 1", got)
	}
	if err := ledger.Validate(); err != nil {
		t.Fatalf("Validate(): %v", err)
	}
}

func TestApplyRenamesConflictingIdentifiers(t *testing.T) {
	ledger := newMerge(t)
	registerNamespace(t, ledger, "s-1")
	registerNamespace(t, ledger, "s-2")
	beginPlan(t, ledger, "s-1", "s-2")
	stageEntity(t, ledger, "s-1", "character", "char-1")
	stageEntity(t, ledger, "s-2", "character", "char-1")
	receipt := applyPlan(t, ledger)
	if receipt.Merged != 2 || receipt.Renamed != 1 {
		t.Fatalf("Apply() = %+v, want one conflict renamed", receipt)
	}
	if view, ok := ledger.Resolve("char-1"); !ok || view.Namespace != "s-1" || view.Unified != "char-1" {
		t.Fatalf("Resolve(char-1) = %+v/%v, want the first namespace to keep the name", view, ok)
	}
	if view, ok := ledger.Resolve("char-1@s-2"); !ok || view.Namespace != "s-2" || view.Unified != "char-1@s-2" {
		t.Fatalf("Resolve(char-1@s-2) = %+v/%v, want the incoming entity renamed", view, ok)
	}
	if got := ledger.EntityCount("character"); got != 2 {
		t.Fatalf("EntityCount(character) = %d, want 2", got)
	}
	wantStrings(t, "Entities(character)", ledger.Entities("character"), []string{"char-1", "char-1@s-2"})
	first, ok := ledger.Mapping("s-1", "character", "char-1")
	if !ok || first != (impl.MappingView{Kind: "character", Namespace: "s-1", Local: "char-1", Unified: "char-1", Renamed: false}) {
		t.Fatalf("Mapping(s-1, character, char-1) = %+v/%v, want the plain row", first, ok)
	}
	second, ok := ledger.Mapping("s-2", "character", "char-1")
	if !ok || second != (impl.MappingView{Kind: "character", Namespace: "s-2", Local: "char-1", Unified: "char-1@s-2", Renamed: true}) {
		t.Fatalf("Mapping(s-2, character, char-1) = %+v/%v, want the renamed row", second, ok)
	}
	if got := ledger.Stats().Compared; got != 1 {
		t.Fatalf("Stats().Compared = %d, want one resolved conflict", got)
	}
	if err := ledger.Validate(); err != nil {
		t.Fatalf("Validate(): %v", err)
	}
}

func TestMappingRowsReconcileWithEntities(t *testing.T) {
	ledger := newMerge(t)
	registerNamespace(t, ledger, "s-1")
	registerNamespace(t, ledger, "s-2")
	beginPlan(t, ledger, "s-1", "s-2")
	stageEntity(t, ledger, "s-1", "character", "char-1")
	stageEntity(t, ledger, "s-2", "character", "char-1")
	stageEntity(t, ledger, "s-1", "guild", "guild-1")
	applyPlan(t, ledger)
	rows := ledger.Mappings()
	if len(rows) != 3 {
		t.Fatalf("len(Mappings()) = %d, want 3", len(rows))
	}
	for _, row := range rows {
		view, ok := ledger.Resolve(row.Unified)
		if !ok {
			t.Fatalf("Resolve(%s) = missing, want the unified name of the row", row.Unified)
		}
		if view.Kind != row.Kind || view.Namespace != row.Namespace || view.Name != row.Unified {
			t.Fatalf("Resolve(%s) = %+v, want it to match %+v", row.Unified, view, row)
		}
	}
	total := ledger.EntityCount("character") + ledger.EntityCount("guild") + ledger.EntityCount("mail")
	if total != len(rows) {
		t.Fatalf("entity count %d and mapping rows %d disagree", total, len(rows))
	}
	if got := ledger.Summary(); got != (impl.Summary{
		Namespaces: 2, Entities: 3, Staged: 0, Mappings: 3, Renames: 0, Revision: 1,
	}) {
		t.Fatalf("Summary() = %+v, want three entities over three mappings", got)
	}
	if err := ledger.Validate(); err != nil {
		t.Fatalf("Validate(): %v", err)
	}
}

func TestCancelClosesPlanWithoutCommit(t *testing.T) {
	ledger := newMerge(t)
	registerNamespace(t, ledger, "s-1")
	registerNamespace(t, ledger, "s-2")
	beginPlan(t, ledger, "s-1", "s-2")
	stageEntity(t, ledger, "s-1", "character", "char-1")
	stageEntity(t, ledger, "s-2", "character", "char-2")
	if err := ledger.Cancel(); err != nil {
		t.Fatalf("Cancel(): %v", err)
	}
	if plan, ok := ledger.Plan(); ok || plan.Open {
		t.Fatalf("Plan() after the cancel = %+v/%v, want it closed", plan, ok)
	}
	if got := ledger.Generation(); got != 0 {
		t.Fatalf("Generation() = %d, want a cancelled plan to leave it at 0", got)
	}
	if got := ledger.Stats().Applied; got != 0 {
		t.Fatalf("Stats().Applied = %d, want a cancelled plan to commit nothing", got)
	}
	beginPlan(t, ledger, "s-1", "s-2")
	stageEntity(t, ledger, "s-1", "character", "char-9")
	receipt := applyPlan(t, ledger)
	if receipt.Merged != 1 || receipt.Revision != 1 {
		t.Fatalf("Apply after the cancel = %+v, want one entity at revision 1", receipt)
	}
	if view, ok := ledger.Resolve("char-9"); !ok || view.Namespace != "s-1" {
		t.Fatalf("Resolve(char-9) = %+v/%v, want the committed entity", view, ok)
	}
	if got := ledger.Stats().Applied; got != 1 {
		t.Fatalf("Stats().Applied = %d, want 1", got)
	}
	if err := ledger.Validate(); err != nil {
		t.Fatalf("Validate(): %v", err)
	}
}

func TestRejectUnknownAndDuplicateArguments(t *testing.T) {
	ledger := newMerge(t)
	if err := ledger.RegisterNamespace(""); !errors.Is(err, impl.ErrArgument) {
		t.Fatalf("RegisterNamespace with an empty name = %v, want ErrArgument", err)
	}
	registerNamespace(t, ledger, "s-1")
	registerNamespace(t, ledger, "s-2")
	if err := ledger.RegisterNamespace("s-1"); !errors.Is(err, impl.ErrDuplicateNamespace) {
		t.Fatalf("repeated RegisterNamespace = %v, want ErrDuplicateNamespace", err)
	}
	if _, err := ledger.Begin("s-1", "s-9"); !errors.Is(err, impl.ErrUnknownNamespace) {
		t.Fatalf("Begin with an unknown namespace = %v, want ErrUnknownNamespace", err)
	}
	beginPlan(t, ledger, "s-1", "s-2")
	if err := ledger.Stage("s-9", "character", "char-1"); !errors.Is(err, impl.ErrUnknownNamespace) {
		t.Fatalf("Stage on an unknown namespace = %v, want ErrUnknownNamespace", err)
	}
	if err := ledger.Stage("s-1", "pet", "pet-1"); !errors.Is(err, impl.ErrUnknownKind) {
		t.Fatalf("Stage with an unknown kind = %v, want ErrUnknownKind", err)
	}
	if err := ledger.Stage("s-1", "character", ""); !errors.Is(err, impl.ErrArgument) {
		t.Fatalf("Stage with an empty identifier = %v, want ErrArgument", err)
	}
	stageEntity(t, ledger, "s-1", "character", "char-1")
	if err := ledger.Stage("s-1", "character", "char-1"); !errors.Is(err, impl.ErrDuplicateStage) {
		t.Fatalf("repeated Stage = %v, want ErrDuplicateStage", err)
	}
	if got := ledger.Stats().Rejects; got != 6 {
		t.Fatalf("Stats().Rejects = %d, want 6", got)
	}
	if got := ledger.Generation(); got != 0 {
		t.Fatalf("Generation() = %d, want rejected calls to leave it at 0", got)
	}
	if err := ledger.Validate(); err != nil {
		t.Fatalf("Validate(): %v", err)
	}
}

func TestRejectInvalidPlanSteps(t *testing.T) {
	ledger := newMerge(t)
	registerNamespace(t, ledger, "s-1")
	registerNamespace(t, ledger, "s-2")
	registerNamespace(t, ledger, "s-3")
	if _, err := ledger.Apply(); !errors.Is(err, impl.ErrNoPlan) {
		t.Fatalf("Apply without a plan = %v, want ErrNoPlan", err)
	}
	if err := ledger.Cancel(); !errors.Is(err, impl.ErrNoPlan) {
		t.Fatalf("Cancel without a plan = %v, want ErrNoPlan", err)
	}
	if err := ledger.Stage("s-1", "character", "char-1"); !errors.Is(err, impl.ErrNoPlan) {
		t.Fatalf("Stage without a plan = %v, want ErrNoPlan", err)
	}
	if _, err := ledger.Begin("s-1", "s-1"); !errors.Is(err, impl.ErrArgument) {
		t.Fatalf("Begin with one namespace on both sides = %v, want ErrArgument", err)
	}
	beginPlan(t, ledger, "s-1", "s-2")
	if _, err := ledger.Begin("s-1", "s-3"); !errors.Is(err, impl.ErrPlanOpen) {
		t.Fatalf("Begin while a plan is open = %v, want ErrPlanOpen", err)
	}
	if err := ledger.Stage("s-3", "character", "char-1"); !errors.Is(err, impl.ErrPlanNamespace) {
		t.Fatalf("Stage on a namespace outside the plan = %v, want ErrPlanNamespace", err)
	}
	if plan, ok := ledger.Plan(); !ok || !plan.Open {
		t.Fatalf("Plan() after the rejections = %+v/%v, want the plan still open", plan, ok)
	}
	if got := ledger.Stats().Rejects; got != 5 {
		t.Fatalf("Stats().Rejects = %d, want 5", got)
	}
	if got := ledger.Generation(); got != 0 {
		t.Fatalf("Generation() = %d, want 0", got)
	}
	if err := ledger.Validate(); err != nil {
		t.Fatalf("Validate(): %v", err)
	}
}

func TestRejectRenameMisuse(t *testing.T) {
	ledger := newMerge(t)
	registerNamespace(t, ledger, "s-1")
	registerNamespace(t, ledger, "s-2")
	beginPlan(t, ledger, "s-1", "s-2")
	stageEntity(t, ledger, "s-1", "character", "char-1")
	stageEntity(t, ledger, "s-1", "guild", "guild-1")
	applyPlan(t, ledger)
	if _, err := ledger.Rename("pet", "char-1", "Aria"); !errors.Is(err, impl.ErrUnknownKind) {
		t.Fatalf("Rename of an unknown kind = %v, want ErrUnknownKind", err)
	}
	if _, err := ledger.Rename("character", "ghost", "Aria"); !errors.Is(err, impl.ErrUnknownEntity) {
		t.Fatalf("Rename of an unknown entity = %v, want ErrUnknownEntity", err)
	}
	if _, err := ledger.Rename("character", "char-1", ""); !errors.Is(err, impl.ErrArgument) {
		t.Fatalf("Rename to an empty name = %v, want ErrArgument", err)
	}
	if _, err := ledger.Rename("character", "char-1", "char-1"); !errors.Is(err, impl.ErrRenameTarget) {
		t.Fatalf("Rename onto the same name = %v, want ErrRenameTarget", err)
	}
	if _, err := ledger.Rename("character", "char-1", "guild-1"); !errors.Is(err, impl.ErrDuplicateName) {
		t.Fatalf("Rename onto a taken name = %v, want ErrDuplicateName", err)
	}
	if view, ok := ledger.Resolve("char-1"); !ok || view.Name != "char-1" {
		t.Fatalf("Resolve(char-1) after the rejections = %+v/%v, want it unchanged", view, ok)
	}
	if got := ledger.Stats().Rejects; got != 5 {
		t.Fatalf("Stats().Rejects = %d, want 5", got)
	}
	if got := ledger.Generation(); got != 1 {
		t.Fatalf("Generation() = %d, want rejected renames to leave it at 1", got)
	}
	if err := ledger.Validate(); err != nil {
		t.Fatalf("Validate(): %v", err)
	}
}

func TestEntityNamespaceAndMappingQuotas(t *testing.T) {
	cfg := impl.Config{
		MaxEntities:   4,
		MaxNamespaces: 2,
		MaxMappings:   2,
		MaxScan:       16,
	}
	ledger := impl.NewServerMerge(cfg)
	registerNamespace(t, ledger, "s-1")
	registerNamespace(t, ledger, "s-2")
	if err := ledger.RegisterNamespace("s-3"); !errors.Is(err, impl.ErrNamespaceLimit) {
		t.Fatalf("RegisterNamespace past the namespace capacity = %v, want ErrNamespaceLimit", err)
	}
	beginPlan(t, ledger, "s-1", "s-2")
	stageEntity(t, ledger, "s-1", "character", "char-1")
	stageEntity(t, ledger, "s-2", "character", "char-2")
	stageEntity(t, ledger, "s-1", "guild", "guild-1")
	if _, err := ledger.Apply(); !errors.Is(err, impl.ErrMappingLimit) {
		t.Fatalf("Apply past the mapping capacity = %v, want ErrMappingLimit", err)
	}
	if plan, ok := ledger.Plan(); !ok || plan.Staged != 3 {
		t.Fatalf("Plan() after the rejected apply = %+v/%v, want the plan kept", plan, ok)
	}
	wider := cfg
	wider.MaxMappings = 4
	if err := ledger.Configure(wider); err != nil {
		t.Fatalf("Configure(%+v): %v", wider, err)
	}
	receipt := applyPlan(t, ledger)
	if receipt.Merged != 3 || receipt.Revision != 1 {
		t.Fatalf("Apply after the wider mapping ceiling = %+v, want three entities", receipt)
	}
	beginPlan(t, ledger, "s-2", "s-1")
	stageEntity(t, ledger, "s-2", "character", "char-9")
	if err := ledger.Stage("s-2", "character", "char-10"); !errors.Is(err, impl.ErrEntityLimit) {
		t.Fatalf("Stage past the entity capacity = %v, want ErrEntityLimit", err)
	}
	if err := ledger.Cancel(); err != nil {
		t.Fatalf("Cancel(): %v", err)
	}
	stats := ledger.Stats()
	if stats.Applied != 1 || stats.Rejects != 3 || stats.Entities != 3 || stats.Mappings != 3 {
		t.Fatalf("Stats() = %+v, want three entities over three mappings and three rejections", stats)
	}
	if got := ledger.Config(); got != wider {
		t.Fatalf("Config() = %+v, want %+v", got, wider)
	}
	if err := ledger.Validate(); err != nil {
		t.Fatalf("Validate(): %v", err)
	}
}

func TestScanBudgetAndComparisonCount(t *testing.T) {
	ledger := newMerge(t)
	registerNamespace(t, ledger, "s-1")
	registerNamespace(t, ledger, "s-2")
	beginPlan(t, ledger, "s-1", "s-2")
	stageEntity(t, ledger, "s-1", "character", "char-1")
	stageEntity(t, ledger, "s-2", "character", "char-1")
	stageEntity(t, ledger, "s-1", "guild", "guild-1")
	receipt := applyPlan(t, ledger)
	if receipt.Merged != 3 || receipt.Renamed != 1 {
		t.Fatalf("Apply() = %+v, want three entities with one renaming", receipt)
	}
	if receipt.Scanned > ledger.Config().MaxScan {
		t.Fatalf("Apply().Scanned = %d, want at most %d", receipt.Scanned, ledger.Config().MaxScan)
	}
	renamed := renameEntity(t, ledger, "guild", "guild-1", "Ember")
	if renamed.Renames != 1 || renamed.Scanned > ledger.Config().MaxScan {
		t.Fatalf("Rename() = %+v, want one rename inside the scan budget", renamed)
	}
	stats := ledger.Stats()
	if stats.Compared != 1 || stats.Renamed != 1 || stats.Staged != 3 {
		t.Fatalf("Stats() = %+v, want one conflict compared and one rename", stats)
	}
	if stats.Scanned < 1 || stats.Scanned > ledger.Config().MaxScan {
		t.Fatalf("Stats().Scanned = %d, want between 1 and %d", stats.Scanned, ledger.Config().MaxScan)
	}
	if got := len(ledger.Mappings()); got != 3 {
		t.Fatalf("len(Mappings()) = %d, want the mapping table to follow the three entities", got)
	}
	if got := ledger.Summary().Renames; got != 1 {
		t.Fatalf("Summary().Renames = %d, want 1", got)
	}
	if err := ledger.Validate(); err != nil {
		t.Fatalf("Validate(): %v", err)
	}
}

func TestSnapshotRoundTripKeepsMappings(t *testing.T) {
	source := newMerge(t)
	registerNamespace(t, source, "s-1")
	registerNamespace(t, source, "s-2")
	beginPlan(t, source, "s-1", "s-2")
	stageEntity(t, source, "s-1", "character", "char-1")
	stageEntity(t, source, "s-2", "character", "char-1")
	stageEntity(t, source, "s-1", "guild", "guild-1")
	applyPlan(t, source)
	renameEntity(t, source, "character", "char-1@s-2", "Aria-2")
	data, err := source.Snapshot()
	if err != nil {
		t.Fatalf("Snapshot: %v", err)
	}
	if len(data) < 2 {
		t.Fatalf("Snapshot returned %d bytes, want a complete payload", len(data))
	}
	fresh := impl.NewServerMerge(impl.Config{
		MaxEntities:   20,
		MaxNamespaces: 10,
		MaxMappings:   30,
		MaxScan:       64,
	})
	if err := fresh.Restore(data); err != nil {
		t.Fatalf("Restore: %v", err)
	}
	if got := fresh.Config(); got != testMergeConfig() {
		t.Fatalf("Config() after restore = %+v, want the snapshot bounds %+v", got, testMergeConfig())
	}
	if got := fresh.Generation(); got != source.Generation() {
		t.Fatalf("Generation() after restore = %d, want %d", got, source.Generation())
	}
	if view, ok := fresh.Resolve("Aria-2"); !ok || view != (impl.EntityView{
		Kind: "character", Name: "Aria-2", Namespace: "s-2", Unified: "Aria-2", Renames: 1, Revision: 2,
	}) {
		t.Fatalf("Resolve(Aria-2) after restore = %+v/%v, want the renamed entity", view, ok)
	}
	if view, ok := fresh.Resolve("guild-1"); !ok || view.Namespace != "s-1" {
		t.Fatalf("Resolve(guild-1) after restore = %+v/%v, want the merged guild", view, ok)
	}
	wantStrings(t, "Entities(character)", fresh.Entities("character"), []string{"Aria-2", "char-1"})
	if got := len(fresh.Mappings()); got != 3 {
		t.Fatalf("len(Mappings()) after restore = %d, want 3", got)
	}
	row, ok := fresh.Mapping("s-2", "character", "char-1")
	if !ok || row.Unified != "Aria-2" || !row.Renamed {
		t.Fatalf("Mapping(s-2, character, char-1) after restore = %+v/%v, want it pointing at the new name", row, ok)
	}
	registerNamespace(t, fresh, "s-3")
	beginPlan(t, fresh, "s-3", "s-1")
	stageEntity(t, fresh, "s-3", "mail", "mail-1")
	applied := applyPlan(t, fresh)
	if applied.Merged != 1 || applied.Revision != 3 {
		t.Fatalf("Apply after restore = %+v, want one mail at revision 3", applied)
	}
	if got := fresh.Stats().Restores; got != 1 {
		t.Fatalf("Stats().Restores = %d, want 1", got)
	}
	if err := fresh.Validate(); err != nil {
		t.Fatalf("Validate(): %v", err)
	}
}

func TestRejectMalformedSnapshots(t *testing.T) {
	source := newMerge(t)
	registerNamespace(t, source, "s-1")
	registerNamespace(t, source, "s-2")
	beginPlan(t, source, "s-1", "s-2")
	stageEntity(t, source, "s-1", "character", "char-1")
	applyPlan(t, source)
	data, err := source.Snapshot()
	if err != nil {
		t.Fatalf("Snapshot: %v", err)
	}
	fresh := newMerge(t)
	if err := fresh.Restore(data); err != nil {
		t.Fatalf("Restore: %v", err)
	}
	revision := fresh.Generation()
	for i, payload := range [][]byte{nil, []byte("not-a-merge-snapshot"), data[:len(data)/2]} {
		if err := fresh.Restore(payload); !errors.Is(err, impl.ErrSnapshot) {
			t.Fatalf("Restore(payload %d, %d bytes) = %v, want ErrSnapshot", i, len(payload), err)
		}
		if view, ok := fresh.Resolve("char-1"); !ok || view.Name != "char-1" {
			t.Fatalf("Resolve(char-1) after rejected payload %d = %+v/%v, want it unchanged", i, view, ok)
		}
		if got := fresh.Generation(); got != revision {
			t.Fatalf("Generation() after rejected payload %d = %d, want %d", i, got, revision)
		}
	}
	if got := fresh.Stats().Restores; got != 1 {
		t.Fatalf("Stats().Restores = %d, want rejected payloads to leave it at 1", got)
	}
	if got := len(fresh.Mappings()); got != 1 {
		t.Fatalf("len(Mappings()) = %d, want 1", got)
	}
	if err := fresh.Validate(); err != nil {
		t.Fatalf("Validate(): %v", err)
	}
}

func TestParallelRenamesOnDistinctEntities(t *testing.T) {
	ledger := newMerge(t)
	registerNamespace(t, ledger, "s-1")
	registerNamespace(t, ledger, "s-2")
	beginPlan(t, ledger, "s-1", "s-2")
	for _, local := range []string{"char-1", "char-2"} {
		stageEntity(t, ledger, "s-1", "character", local)
		stageEntity(t, ledger, "s-2", "character", local)
	}
	applyPlan(t, ledger)
	jobs := []struct {
		from string
		to   string
	}{
		{"char-1", "Aria-1"},
		{"char-2", "Aria-2"},
		{"char-1@s-2", "Bram-1"},
		{"char-2@s-2", "Bram-2"},
	}
	var wg sync.WaitGroup
	failures := make(chan error, len(jobs))
	for _, job := range jobs {
		wg.Add(1)
		go func(from, to string) {
			defer wg.Done()
			if _, err := ledger.Rename("character", from, to); err != nil {
				failures <- err
			}
		}(job.from, job.to)
	}
	wg.Wait()
	close(failures)
	for err := range failures {
		t.Fatalf("Rename: %v", err)
	}
	for _, job := range jobs {
		view, ok := ledger.Resolve(job.to)
		if !ok || view.Name != job.to || view.Renames != 1 {
			t.Fatalf("Resolve(%s) = %+v/%v, want the renamed entity", job.to, view, ok)
		}
	}
	wantStrings(t, "Entities(character)", ledger.Entities("character"), []string{"Aria-1", "Aria-2", "Bram-1", "Bram-2"})
	stats := ledger.Stats()
	if stats.Renamed != int64(len(jobs)) || stats.Rejects != 0 || stats.Entities != 4 {
		t.Fatalf("Stats() = %+v, want four parallel renames", stats)
	}
	if err := ledger.Validate(); err != nil {
		t.Fatalf("Validate(): %v", err)
	}
}
