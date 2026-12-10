package task

import (
	"errors"
	"slices"
	"sync"
	"testing"

	impl "gsb/batch68-go-security-cbom-inventory"
)

func testCBOMConfig() impl.Config {
	return impl.Config{
		MaxAssets:       6,
		MaxDependencies: 4,
		MaxScan:         32,
	}
}

func newCBOM(t *testing.T) *impl.CryptoAssetInventory {
	t.Helper()
	return impl.NewCryptoAssetInventory(testCBOMConfig())
}

func mustAsset(t *testing.T, inventory *impl.CryptoAssetInventory, spec impl.AssetSpec) impl.AssetView {
	t.Helper()
	view, err := inventory.RegisterAsset(spec)
	if err != nil {
		t.Fatalf("RegisterAsset(%s): %v", spec.ID, err)
	}
	return view
}

func mustDependency(t *testing.T, inventory *impl.CryptoAssetInventory, asset, dependsOn string) impl.DependencyView {
	t.Helper()
	view, err := inventory.AddDependency(asset, dependsOn)
	if err != nil {
		t.Fatalf("AddDependency(%s, %s): %v", asset, dependsOn, err)
	}
	return view
}

func checkCBOMScan(t *testing.T, scanned, max int) {
	t.Helper()
	if scanned < 1 || scanned > max {
		t.Fatalf("operation scanned %d entries, want between 1 and %d", scanned, max)
	}
}

func TestNewInventoryReportsEmptyShape(t *testing.T) {
	inventory := impl.NewCryptoAssetInventory(testCBOMConfig())
	if got := inventory.Config(); got != testCBOMConfig() {
		t.Fatalf("Config() = %+v, want %+v", got, testCBOMConfig())
	}
	if got := inventory.Generation(); got != 0 {
		t.Fatalf("Generation() = %d, want 0", got)
	}
	if got := inventory.AssetCount(); got != 0 {
		t.Fatalf("AssetCount() = %d, want 0", got)
	}
	if got := inventory.Assets(); len(got) != 0 {
		t.Fatalf("Assets() = %v, want none", got)
	}
	if view, ok := inventory.Asset("a1"); ok || view.ID != "" {
		t.Fatalf("Asset(a1) = %+v/%v, want no asset", view, ok)
	}
	if got := inventory.Dependencies("a1"); len(got) != 0 {
		t.Fatalf("Dependencies(a1) = %v, want none", got)
	}
	if got := inventory.Dependents("a1"); len(got) != 0 {
		t.Fatalf("Dependents(a1) = %v, want none", got)
	}
	if got := inventory.DependencyCount("a1"); got != 0 {
		t.Fatalf("DependencyCount(a1) = %d, want 0", got)
	}
	if got := inventory.AssetsByAlgorithm("rsa2048"); len(got) != 0 {
		t.Fatalf("AssetsByAlgorithm(rsa2048) = %v, want none", got)
	}
	if got := inventory.AssetsByKey("k1"); len(got) != 0 {
		t.Fatalf("AssetsByKey(k1) = %v, want none", got)
	}
	if got := inventory.Summary(); got != (impl.Summary{}) {
		t.Fatalf("Summary() = %+v, want zero shape", got)
	}
	if got := inventory.Stats(); got != (impl.Stats{}) {
		t.Fatalf("Stats() = %+v, want zero counters", got)
	}
	if got := inventory.LastMigration(); got != (impl.MigrationReport{}) {
		t.Fatalf("LastMigration() = %+v, want zero", got)
	}
	if got := inventory.LastAudit(); got != (impl.AuditReport{}) {
		t.Fatalf("LastAudit() = %+v, want zero", got)
	}
	if err := inventory.Validate(); err != nil {
		t.Fatalf("Validate() on an empty inventory: %v", err)
	}
}

func TestConfigureAcceptsShrinkAndRejectsBadBounds(t *testing.T) {
	inventory := newCBOM(t)
	mustAsset(t, inventory, impl.AssetSpec{ID: "a1", Algorithm: "rsa2048", Kind: "cert", KeyID: "k1"})
	mustAsset(t, inventory, impl.AssetSpec{ID: "a2", Algorithm: "aes256", Kind: "key", KeyID: "k2"})
	mustAsset(t, inventory, impl.AssetSpec{ID: "a3", Algorithm: "rsa2048", Kind: "cert", KeyID: "k3"})
	shrink := testCBOMConfig()
	shrink.MaxAssets = 1
	if err := inventory.Configure(shrink); err != nil {
		t.Fatalf("Configure with a smaller asset cap: %v", err)
	}
	if got := inventory.Config(); got != shrink {
		t.Fatalf("Config() = %+v, want %+v", got, shrink)
	}
	if got := inventory.AssetCount(); got != 3 {
		t.Fatalf("AssetCount() = %d, want the registered assets kept", got)
	}
	if _, err := inventory.RegisterAsset(impl.AssetSpec{ID: "a4", Algorithm: "aes256", Kind: "key", KeyID: "k4"}); !errors.Is(err, impl.ErrAssetLimit) {
		t.Fatalf("RegisterAsset past the shrunken cap = %v, want ErrAssetLimit", err)
	}
	if err := inventory.Configure(impl.Config{}); !errors.Is(err, impl.ErrConfig) {
		t.Fatalf("Configure with zero bounds = %v, want ErrConfig", err)
	}
	negative := testCBOMConfig()
	negative.MaxDependencies = -1
	if err := inventory.Configure(negative); !errors.Is(err, impl.ErrConfig) {
		t.Fatalf("Configure with a negative dependency cap = %v, want ErrConfig", err)
	}
	if got := inventory.Config(); got != shrink {
		t.Fatalf("Config() after rejected configures = %+v, want %+v", got, shrink)
	}
	wide := testCBOMConfig()
	wide.MaxAssets = 8
	if err := inventory.Configure(wide); err != nil {
		t.Fatalf("Configure(%+v): %v", wide, err)
	}
	mustAsset(t, inventory, impl.AssetSpec{ID: "a4", Algorithm: "aes256", Kind: "key", KeyID: "k4"})
	stats := inventory.Stats()
	if stats.Assets != 4 || stats.Rejected != 3 || stats.AssetsHeld != 4 || stats.Revision != 4 {
		t.Fatalf("Stats() = %+v, want four assets and three rejections", stats)
	}
	if err := inventory.Validate(); err != nil {
		t.Fatalf("Validate(): %v", err)
	}
}

func TestRegisterAssetsIndexesAlgorithmAndKey(t *testing.T) {
	inventory := newCBOM(t)
	first := mustAsset(t, inventory, impl.AssetSpec{ID: "a1", Algorithm: "rsa2048", Kind: "cert", Owner: "team-a", KeyID: "k1"})
	if first != (impl.AssetView{
		ID: "a1", Algorithm: "rsa2048", Kind: "cert", Owner: "team-a", KeyID: "k1", KeyGeneration: 1, Generation: 1,
	}) {
		t.Fatalf("RegisterAsset(a1) = %+v, want a fresh key-bound asset", first)
	}
	mustAsset(t, inventory, impl.AssetSpec{ID: "a2", Algorithm: "aes256", Kind: "key", Owner: "team-b", KeyID: "k1"})
	mustAsset(t, inventory, impl.AssetSpec{ID: "a3", Algorithm: "rsa2048", Kind: "cert", Owner: "team-c", KeyID: "k3"})
	views := inventory.Assets()
	if len(views) != 3 || views[0].ID != "a1" || views[1].ID != "a2" || views[2].ID != "a3" {
		t.Fatalf("Assets() = %+v, want ascending identifiers", views)
	}
	if got := inventory.AssetsByAlgorithm("rsa2048"); !slices.Equal(got, []string{"a1", "a3"}) {
		t.Fatalf("AssetsByAlgorithm(rsa2048) = %v, want a1 and a3", got)
	}
	if got := inventory.AssetsByKey("k1"); !slices.Equal(got, []string{"a1", "a2"}) {
		t.Fatalf("AssetsByKey(k1) = %v, want the shared key binding", got)
	}
	if got := inventory.AssetsByAlgorithm("aes256"); !slices.Equal(got, []string{"a2"}) {
		t.Fatalf("AssetsByAlgorithm(aes256) = %v, want a2", got)
	}
	if _, err := inventory.RegisterAsset(impl.AssetSpec{ID: "", Algorithm: "aes256", Kind: "key", KeyID: "k1"}); !errors.Is(err, impl.ErrArgument) {
		t.Fatalf("RegisterAsset with an empty identifier = %v, want ErrArgument", err)
	}
	if _, err := inventory.RegisterAsset(impl.AssetSpec{ID: "a4", Algorithm: "", Kind: "key", KeyID: "k1"}); !errors.Is(err, impl.ErrArgument) {
		t.Fatalf("RegisterAsset with an empty algorithm = %v, want ErrArgument", err)
	}
	if _, err := inventory.RegisterAsset(impl.AssetSpec{ID: "a4", Algorithm: "aes256", Kind: "", KeyID: "k1"}); !errors.Is(err, impl.ErrArgument) {
		t.Fatalf("RegisterAsset with an empty kind = %v, want ErrArgument", err)
	}
	if _, err := inventory.RegisterAsset(impl.AssetSpec{ID: "a4", Algorithm: "aes256", Kind: "key", KeyID: ""}); !errors.Is(err, impl.ErrArgument) {
		t.Fatalf("RegisterAsset with an empty key identifier = %v, want ErrArgument", err)
	}
	if _, err := inventory.RegisterAsset(impl.AssetSpec{ID: "a1", Algorithm: "aes256", Kind: "key", KeyID: "k1"}); !errors.Is(err, impl.ErrDuplicateAsset) {
		t.Fatalf("repeated RegisterAsset = %v, want ErrDuplicateAsset", err)
	}
	stats := inventory.Stats()
	if stats.Assets != 3 || stats.Rejected != 5 || stats.Revision != 3 {
		t.Fatalf("Stats() = %+v, want three assets over five rejections", stats)
	}
	if got := inventory.Summary(); got != (impl.Summary{Assets: 3, Algorithms: 2, Revision: 3}) {
		t.Fatalf("Summary() = %+v, want three assets over two algorithms", got)
	}
	if err := inventory.Validate(); err != nil {
		t.Fatalf("Validate(): %v", err)
	}
}

func TestAddDependencyBuildsBothIndexes(t *testing.T) {
	inventory := newCBOM(t)
	mustAsset(t, inventory, impl.AssetSpec{ID: "a1", Algorithm: "rsa2048", Kind: "cert", KeyID: "k1"})
	mustAsset(t, inventory, impl.AssetSpec{ID: "a2", Algorithm: "aes256", Kind: "key", KeyID: "k2"})
	mustAsset(t, inventory, impl.AssetSpec{ID: "a3", Algorithm: "aes256", Kind: "key", KeyID: "k3"})
	edge := mustDependency(t, inventory, "a1", "a2")
	if edge != (impl.DependencyView{Asset: "a1", DependsOn: "a2"}) {
		t.Fatalf("AddDependency(a1, a2) = %+v, want the recorded edge", edge)
	}
	mustDependency(t, inventory, "a1", "a3")
	if got := inventory.Dependencies("a1"); !slices.Equal(got, []string{"a2", "a3"}) {
		t.Fatalf("Dependencies(a1) = %v, want both dependencies", got)
	}
	if got := inventory.Dependents("a2"); !slices.Equal(got, []string{"a1"}) {
		t.Fatalf("Dependents(a2) = %v, want the depending asset", got)
	}
	if got := inventory.DependencyCount("a1"); got != 2 {
		t.Fatalf("DependencyCount(a1) = %d, want 2", got)
	}
	if _, err := inventory.AddDependency("a1", "a2"); !errors.Is(err, impl.ErrDuplicateDependency) {
		t.Fatalf("repeated AddDependency = %v, want ErrDuplicateDependency", err)
	}
	if _, err := inventory.AddDependency("a3", "a1"); !errors.Is(err, impl.ErrDependencyCycle) {
		t.Fatalf("AddDependency closing a cycle = %v, want ErrDependencyCycle", err)
	}
	if _, err := inventory.AddDependency("a1", "a1"); !errors.Is(err, impl.ErrSelfDependency) {
		t.Fatalf("AddDependency on itself = %v, want ErrSelfDependency", err)
	}
	if _, err := inventory.AddDependency("a1", "ghost"); !errors.Is(err, impl.ErrUnknownAsset) {
		t.Fatalf("AddDependency on an unknown asset = %v, want ErrUnknownAsset", err)
	}
	stats := inventory.Stats()
	if stats.Dependencies != 2 || stats.Rejected != 4 || stats.Revision != 5 {
		t.Fatalf("Stats() = %+v, want two edges over four rejections", stats)
	}
	if got := inventory.Summary(); got != (impl.Summary{Assets: 3, Algorithms: 2, Dependencies: 2, Revision: 5}) {
		t.Fatalf("Summary() = %+v, want two recorded edges", got)
	}
	if err := inventory.Validate(); err != nil {
		t.Fatalf("Validate(): %v", err)
	}
}

func TestRemoveDependencyUpdatesForwardSet(t *testing.T) {
	inventory := newCBOM(t)
	mustAsset(t, inventory, impl.AssetSpec{ID: "a1", Algorithm: "rsa2048", Kind: "cert", KeyID: "k1"})
	mustAsset(t, inventory, impl.AssetSpec{ID: "a2", Algorithm: "aes256", Kind: "key", KeyID: "k2"})
	mustAsset(t, inventory, impl.AssetSpec{ID: "a3", Algorithm: "aes256", Kind: "key", KeyID: "k3"})
	mustDependency(t, inventory, "a1", "a2")
	mustDependency(t, inventory, "a1", "a3")
	removed, err := inventory.RemoveDependency("a1", "a2")
	if err != nil {
		t.Fatalf("RemoveDependency(a1, a2): %v", err)
	}
	if removed != (impl.DependencyView{Asset: "a1", DependsOn: "a2"}) {
		t.Fatalf("RemoveDependency = %+v, want the dropped edge", removed)
	}
	if got := inventory.Dependencies("a1"); !slices.Equal(got, []string{"a3"}) {
		t.Fatalf("Dependencies(a1) = %v, want only the remaining edge", got)
	}
	if got := inventory.DependencyCount("a1"); got != 1 {
		t.Fatalf("DependencyCount(a1) = %d, want 1", got)
	}
	if got := inventory.Summary().Dependencies; got != 1 {
		t.Fatalf("Summary().Dependencies = %d, want 1", got)
	}
	if _, err := inventory.RemoveDependency("a1", "a2"); !errors.Is(err, impl.ErrUnknownDependency) {
		t.Fatalf("repeated RemoveDependency = %v, want ErrUnknownDependency", err)
	}
	if _, err := inventory.RemoveDependency("ghost", "a2"); !errors.Is(err, impl.ErrUnknownAsset) {
		t.Fatalf("RemoveDependency on an unknown asset = %v, want ErrUnknownAsset", err)
	}
	stats := inventory.Stats()
	if stats.Removals != 1 || stats.Rejected != 2 || stats.Revision != 6 {
		t.Fatalf("Stats() = %+v, want one removal over two rejections", stats)
	}
	if err := inventory.Validate(); err != nil {
		t.Fatalf("Validate(): %v", err)
	}
}

func TestMigrateAssetChangesAlgorithm(t *testing.T) {
	inventory := newCBOM(t)
	mustAsset(t, inventory, impl.AssetSpec{ID: "a1", Algorithm: "rsa2048", Kind: "cert", KeyID: "k1"})
	report, err := inventory.MigrateAsset("a1", "ml-kem")
	if err != nil {
		t.Fatalf("MigrateAsset: %v", err)
	}
	checkCBOMScan(t, report.Scanned, inventory.Config().MaxScan)
	report.Scanned = 0
	if report != (impl.MigrationReport{Asset: "a1", From: "rsa2048", To: "ml-kem", Revision: 3}) {
		t.Fatalf("MigrateAsset = %+v, want the algorithm moved at revision 3", report)
	}
	view, ok := inventory.Asset("a1")
	if !ok || view.Algorithm != "ml-kem" || !view.Migrated || view.KeyGeneration != 1 || view.Generation != 2 {
		t.Fatalf("Asset(a1) = %+v/%v, want the migrated asset", view, ok)
	}
	if got := inventory.LastMigration(); got != (impl.MigrationReport{Asset: "a1", From: "rsa2048", To: "ml-kem", Revision: 3}) {
		t.Fatalf("LastMigration() = %+v, want the accepted migration", got)
	}
	if got := inventory.Summary(); got.Assets != 1 || got.Migrated != 1 || got.Revision != 3 {
		t.Fatalf("Summary() = %+v, want one migrated asset", got)
	}
	stats := inventory.Stats()
	if stats.Migrations != 1 || stats.Updates != 0 || stats.KeyRotations != 0 {
		t.Fatalf("Stats() = %+v, want one migration", stats)
	}
	if err := inventory.Validate(); err != nil {
		t.Fatalf("Validate(): %v", err)
	}
}

func TestRotateKeyAndUpdateAsset(t *testing.T) {
	inventory := newCBOM(t)
	mustAsset(t, inventory, impl.AssetSpec{ID: "a1", Algorithm: "rsa2048", Kind: "cert", KeyID: "k1"})
	rotated, err := inventory.RotateKey("a1", "k2")
	if err != nil {
		t.Fatalf("RotateKey: %v", err)
	}
	if rotated.KeyID != "k2" || rotated.KeyGeneration != 2 || rotated.Generation != 2 {
		t.Fatalf("RotateKey = %+v, want the new key at generation two", rotated)
	}
	if _, err := inventory.UpdateAsset("a1", "ml-dsa", "k2", 1); !errors.Is(err, impl.ErrAssetGeneration) {
		t.Fatalf("UpdateAsset under the previous generation = %v, want ErrAssetGeneration", err)
	}
	updated, err := inventory.UpdateAsset("a1", "ml-dsa", "k2", 2)
	if err != nil {
		t.Fatalf("UpdateAsset: %v", err)
	}
	if updated.Algorithm != "ml-dsa" || updated.KeyID != "k2" || updated.KeyGeneration != 2 || updated.Generation != 3 {
		t.Fatalf("UpdateAsset = %+v, want the asset moved to the new algorithm", updated)
	}
	if view, ok := inventory.Asset("a1"); !ok || view.Algorithm != "ml-dsa" || view.KeyID != "k2" {
		t.Fatalf("Asset(a1) = %+v/%v, want the new algorithm and key", view, ok)
	}
	stats := inventory.Stats()
	if stats.KeyRotations != 1 || stats.Updates != 1 || stats.Rejected != 1 || stats.Revision != 3 {
		t.Fatalf("Stats() = %+v, want one rotation and one update", stats)
	}
	if err := inventory.Validate(); err != nil {
		t.Fatalf("Validate(): %v", err)
	}
}

func TestRejectMalformedAssets(t *testing.T) {
	inventory := newCBOM(t)
	if _, err := inventory.RegisterAsset(impl.AssetSpec{ID: "", Algorithm: "aes256", Kind: "key", KeyID: "k1"}); !errors.Is(err, impl.ErrArgument) {
		t.Fatalf("RegisterAsset with an empty identifier = %v, want ErrArgument", err)
	}
	if _, err := inventory.RegisterAsset(impl.AssetSpec{ID: "a1", Algorithm: "", Kind: "key", KeyID: "k1"}); !errors.Is(err, impl.ErrArgument) {
		t.Fatalf("RegisterAsset with an empty algorithm = %v, want ErrArgument", err)
	}
	if _, err := inventory.RegisterAsset(impl.AssetSpec{ID: "a1", Algorithm: "aes256", Kind: "", KeyID: "k1"}); !errors.Is(err, impl.ErrArgument) {
		t.Fatalf("RegisterAsset with an empty kind = %v, want ErrArgument", err)
	}
	if _, err := inventory.RegisterAsset(impl.AssetSpec{ID: "a1", Algorithm: "aes256", Kind: "key", KeyID: ""}); !errors.Is(err, impl.ErrArgument) {
		t.Fatalf("RegisterAsset with an empty key identifier = %v, want ErrArgument", err)
	}
	mustAsset(t, inventory, impl.AssetSpec{ID: "a1", Algorithm: "aes256", Kind: "key", KeyID: "k1"})
	if _, err := inventory.RegisterAsset(impl.AssetSpec{ID: "a1", Algorithm: "rsa2048", Kind: "cert", KeyID: "k2"}); !errors.Is(err, impl.ErrDuplicateAsset) {
		t.Fatalf("repeated RegisterAsset = %v, want ErrDuplicateAsset", err)
	}
	if _, err := inventory.UpdateAsset("ghost", "ml-dsa", "k2", 1); !errors.Is(err, impl.ErrUnknownAsset) {
		t.Fatalf("UpdateAsset on an unknown asset = %v, want ErrUnknownAsset", err)
	}
	if _, err := inventory.UpdateAsset("a1", "ml-dsa", "k2", 0); !errors.Is(err, impl.ErrAssetGeneration) {
		t.Fatalf("UpdateAsset under generation zero = %v, want ErrAssetGeneration", err)
	}
	if _, err := inventory.UpdateAsset("a1", "", "k2", 1); !errors.Is(err, impl.ErrArgument) {
		t.Fatalf("UpdateAsset with an empty algorithm = %v, want ErrArgument", err)
	}
	if _, err := inventory.UpdateAsset("a1", "ml-dsa", "", 1); !errors.Is(err, impl.ErrArgument) {
		t.Fatalf("UpdateAsset with an empty key identifier = %v, want ErrArgument", err)
	}
	if got := inventory.Generation(); got != 1 {
		t.Fatalf("Generation() = %d, want rejected calls to leave it at 1", got)
	}
	if got := inventory.Stats().Rejected; got != 9 {
		t.Fatalf("Stats().Rejected = %d, want 9", got)
	}
	if err := inventory.Validate(); err != nil {
		t.Fatalf("Validate(): %v", err)
	}
}

func TestRejectMalformedDependencies(t *testing.T) {
	inventory := newCBOM(t)
	mustAsset(t, inventory, impl.AssetSpec{ID: "a1", Algorithm: "rsa2048", Kind: "cert", KeyID: "k1"})
	mustAsset(t, inventory, impl.AssetSpec{ID: "a2", Algorithm: "aes256", Kind: "key", KeyID: "k2"})
	if _, err := inventory.AddDependency("a1", "ghost"); !errors.Is(err, impl.ErrUnknownAsset) {
		t.Fatalf("AddDependency on an unknown target = %v, want ErrUnknownAsset", err)
	}
	if _, err := inventory.AddDependency("ghost", "a1"); !errors.Is(err, impl.ErrUnknownAsset) {
		t.Fatalf("AddDependency from an unknown asset = %v, want ErrUnknownAsset", err)
	}
	if _, err := inventory.AddDependency("a1", "a1"); !errors.Is(err, impl.ErrSelfDependency) {
		t.Fatalf("AddDependency on itself = %v, want ErrSelfDependency", err)
	}
	mustDependency(t, inventory, "a1", "a2")
	if _, err := inventory.AddDependency("a1", "a2"); !errors.Is(err, impl.ErrDuplicateDependency) {
		t.Fatalf("repeated AddDependency = %v, want ErrDuplicateDependency", err)
	}
	if _, err := inventory.AddDependency("a2", "a1"); !errors.Is(err, impl.ErrDependencyCycle) {
		t.Fatalf("AddDependency closing a cycle = %v, want ErrDependencyCycle", err)
	}
	if _, err := inventory.RemoveDependency("a1", "ghost"); !errors.Is(err, impl.ErrUnknownAsset) {
		t.Fatalf("RemoveDependency on an unknown target = %v, want ErrUnknownAsset", err)
	}
	if _, err := inventory.RemoveDependency("a2", "a1"); !errors.Is(err, impl.ErrUnknownDependency) {
		t.Fatalf("RemoveDependency on a missing edge = %v, want ErrUnknownDependency", err)
	}
	stats := inventory.Stats()
	if stats.Dependencies != 1 || stats.Rejected != 7 || stats.Revision != 3 {
		t.Fatalf("Stats() = %+v, want one edge over seven rejections", stats)
	}
	if got := inventory.Dependencies("a1"); !slices.Equal(got, []string{"a2"}) {
		t.Fatalf("Dependencies(a1) = %v, want the accepted edge", got)
	}
	if err := inventory.Validate(); err != nil {
		t.Fatalf("Validate(): %v", err)
	}
}

func TestRejectMalformedMigrations(t *testing.T) {
	inventory := newCBOM(t)
	mustAsset(t, inventory, impl.AssetSpec{ID: "a1", Algorithm: "rsa2048", Kind: "cert", KeyID: "k1"})
	if _, err := inventory.BeginMigration("ghost"); !errors.Is(err, impl.ErrUnknownAsset) {
		t.Fatalf("BeginMigration on an unknown asset = %v, want ErrUnknownAsset", err)
	}
	if _, err := inventory.CommitMigration("ghost", "ml-kem"); !errors.Is(err, impl.ErrUnknownTicket) {
		t.Fatalf("CommitMigration on an unknown ticket = %v, want ErrUnknownTicket", err)
	}
	ticket, err := inventory.BeginMigration("a1")
	if err != nil {
		t.Fatalf("BeginMigration: %v", err)
	}
	if ticket.Asset != "a1" || ticket.AssetGeneration != 1 || ticket.Revision != 3 {
		t.Fatalf("BeginMigration = %+v, want the asset generation bound at revision 3", ticket)
	}
	if _, err := inventory.UpdateAsset("a1", "rsa3072", "k2", 1); err != nil {
		t.Fatalf("UpdateAsset: %v", err)
	}
	if _, err := inventory.CommitMigration(ticket.ID, "ml-kem"); !errors.Is(err, impl.ErrStaleTicket) {
		t.Fatalf("CommitMigration after the asset moved = %v, want ErrStaleTicket", err)
	}
	second, err := inventory.BeginMigration("a1")
	if err != nil {
		t.Fatalf("BeginMigration: %v", err)
	}
	if _, err := inventory.CommitMigration(second.ID, ""); !errors.Is(err, impl.ErrArgument) {
		t.Fatalf("CommitMigration with an empty algorithm = %v, want ErrArgument", err)
	}
	report, err := inventory.CommitMigration(second.ID, "ml-kem")
	if err != nil {
		t.Fatalf("CommitMigration: %v", err)
	}
	if report.From != "rsa3072" || report.To != "ml-kem" {
		t.Fatalf("CommitMigration = %+v, want the target algorithm applied", report)
	}
	if _, err := inventory.CommitMigration(second.ID, "ml-dsa"); !errors.Is(err, impl.ErrUnknownTicket) {
		t.Fatalf("repeated CommitMigration = %v, want ErrUnknownTicket", err)
	}
	stats := inventory.Stats()
	if stats.Migrations != 1 || stats.Updates != 1 || stats.Rejected != 5 || stats.Revision != 5 {
		t.Fatalf("Stats() = %+v, want one migration over five rejections", stats)
	}
	if err := inventory.Validate(); err != nil {
		t.Fatalf("Validate(): %v", err)
	}
}

func TestAssetDependencyAndKeyQuotas(t *testing.T) {
	small := impl.NewCryptoAssetInventory(impl.Config{
		MaxAssets:       2,
		MaxDependencies: 4,
		MaxScan:         32,
	})
	mustAsset(t, small, impl.AssetSpec{ID: "a1", Algorithm: "rsa2048", Kind: "cert", KeyID: "k1"})
	mustAsset(t, small, impl.AssetSpec{ID: "a2", Algorithm: "aes256", Kind: "key", KeyID: "k2"})
	if _, err := small.RegisterAsset(impl.AssetSpec{ID: "a3", Algorithm: "aes256", Kind: "key", KeyID: "k3"}); !errors.Is(err, impl.ErrAssetLimit) {
		t.Fatalf("RegisterAsset past the asset capacity = %v, want ErrAssetLimit", err)
	}
	if got := small.Stats().Rejected; got != 1 {
		t.Fatalf("Stats().Rejected = %d, want 1", got)
	}
	if err := small.Validate(); err != nil {
		t.Fatalf("Validate(small): %v", err)
	}
	wide := impl.NewCryptoAssetInventory(impl.Config{
		MaxAssets:       4,
		MaxDependencies: 2,
		MaxScan:         32,
	})
	for _, spec := range []impl.AssetSpec{
		{ID: "a1", Algorithm: "rsa2048", Kind: "cert", KeyID: "k1"},
		{ID: "a2", Algorithm: "aes256", Kind: "key", KeyID: "k2"},
		{ID: "a3", Algorithm: "aes256", Kind: "key", KeyID: "k3"},
		{ID: "a4", Algorithm: "aes256", Kind: "key", KeyID: "k4"},
	} {
		mustAsset(t, wide, spec)
	}
	mustDependency(t, wide, "a1", "a2")
	mustDependency(t, wide, "a1", "a3")
	if _, err := wide.AddDependency("a1", "a4"); !errors.Is(err, impl.ErrDependencyLimit) {
		t.Fatalf("AddDependency past the dependency capacity = %v, want ErrDependencyLimit", err)
	}
	if got := wide.Dependencies("a1"); !slices.Equal(got, []string{"a2", "a3"}) {
		t.Fatalf("Dependencies(a1) = %v, want the two accepted edges", got)
	}
	stats := wide.Stats()
	if stats.Assets != 4 || stats.Dependencies != 2 || stats.Rejected != 1 {
		t.Fatalf("Stats() = %+v, want four assets, two edges and one rejection", stats)
	}
	if err := wide.Validate(); err != nil {
		t.Fatalf("Validate(wide): %v", err)
	}
}

func TestScanBudgetOnAuditAndMigration(t *testing.T) {
	inventory := newCBOM(t)
	max := inventory.Config().MaxScan
	mustAsset(t, inventory, impl.AssetSpec{ID: "a1", Algorithm: "rsa2048", Kind: "cert", KeyID: "k1"})
	mustAsset(t, inventory, impl.AssetSpec{ID: "a2", Algorithm: "aes256", Kind: "key", KeyID: "k2"})
	mustDependency(t, inventory, "a1", "a2")
	audit, err := inventory.AuditDependencies()
	if err != nil {
		t.Fatalf("AuditDependencies: %v", err)
	}
	checkCBOMScan(t, audit.Scanned, max)
	if got := inventory.Generation(); got != 3 {
		t.Fatalf("Generation() after the audit = %d, want the read-only audit to leave it at 3", got)
	}
	report, err := inventory.MigrateAsset("a2", "ml-kem")
	if err != nil {
		t.Fatalf("MigrateAsset: %v", err)
	}
	checkCBOMScan(t, report.Scanned, max)
	if got := inventory.Stats().Scanned; got < 1 || got > max {
		t.Fatalf("Stats().Scanned = %d, want between 1 and %d", got, max)
	}
	if err := inventory.Validate(); err != nil {
		t.Fatalf("Validate(): %v", err)
	}
}

func TestSnapshotRoundTripKeepsInventory(t *testing.T) {
	source := newCBOM(t)
	mustAsset(t, source, impl.AssetSpec{ID: "a1", Algorithm: "rsa2048", Kind: "cert", Owner: "team-a", KeyID: "k1"})
	mustAsset(t, source, impl.AssetSpec{ID: "a2", Algorithm: "aes256", Kind: "key", Owner: "team-b", KeyID: "k1"})
	mustAsset(t, source, impl.AssetSpec{ID: "a3", Algorithm: "rsa2048", Kind: "cert", Owner: "team-c", KeyID: "k3"})
	mustDependency(t, source, "a1", "a2")
	mustDependency(t, source, "a1", "a3")
	data, err := source.Snapshot()
	if err != nil {
		t.Fatalf("Snapshot: %v", err)
	}
	if len(data) < 2 {
		t.Fatalf("Snapshot returned %d bytes, want a complete payload", len(data))
	}
	fresh := impl.NewCryptoAssetInventory(impl.Config{
		MaxAssets:       16,
		MaxDependencies: 16,
		MaxScan:         48,
	})
	if err := fresh.Restore(data); err != nil {
		t.Fatalf("Restore: %v", err)
	}
	if got := fresh.Config(); got != testCBOMConfig() {
		t.Fatalf("Config() after restore = %+v, want the snapshot bounds", got)
	}
	if got := fresh.Generation(); got != 5 {
		t.Fatalf("Generation() after restore = %d, want 5", got)
	}
	if got := fresh.AssetCount(); got != 3 {
		t.Fatalf("AssetCount() after restore = %d, want 3", got)
	}
	if view, ok := fresh.Asset("a1"); !ok || view.Algorithm != "rsa2048" || view.Owner != "team-a" || view.Dependencies != 2 {
		t.Fatalf("Asset(a1) after restore = %+v/%v, want the registered asset", view, ok)
	}
	if got := fresh.AssetsByAlgorithm("rsa2048"); !slices.Equal(got, []string{"a1", "a3"}) {
		t.Fatalf("AssetsByAlgorithm(rsa2048) after restore = %v, want a1 and a3", got)
	}
	if got := fresh.AssetsByKey("k1"); !slices.Equal(got, []string{"a1", "a2"}) {
		t.Fatalf("AssetsByKey(k1) after restore = %v, want the shared binding", got)
	}
	if got := fresh.Dependencies("a1"); !slices.Equal(got, []string{"a2", "a3"}) {
		t.Fatalf("Dependencies(a1) after restore = %v, want both edges", got)
	}
	if got := fresh.Dependents("a2"); !slices.Equal(got, []string{"a1"}) {
		t.Fatalf("Dependents(a2) after restore = %v, want the depending asset", got)
	}
	audit, err := fresh.AuditDependencies()
	if err != nil {
		t.Fatalf("AuditDependencies: %v", err)
	}
	if audit.Mismatched != 0 || audit.Dependencies != 2 || audit.Reverse != 2 {
		t.Fatalf("AuditDependencies = %+v, want both indexes reconciled", audit)
	}
	mustDependency(t, fresh, "a2", "a3")
	if got := fresh.Dependencies("a2"); !slices.Equal(got, []string{"a3"}) {
		t.Fatalf("Dependencies(a2) after restore = %v, want the new edge", got)
	}
	if got := fresh.Stats().Restores; got != 1 {
		t.Fatalf("Stats().Restores = %d, want 1", got)
	}
	if err := fresh.Validate(); err != nil {
		t.Fatalf("Validate(): %v", err)
	}
}

func TestRejectedRestoreLeavesInventoryIntact(t *testing.T) {
	inventory := newCBOM(t)
	mustAsset(t, inventory, impl.AssetSpec{ID: "a1", Algorithm: "rsa2048", Kind: "cert", KeyID: "k1"})
	mustAsset(t, inventory, impl.AssetSpec{ID: "a2", Algorithm: "aes256", Kind: "key", KeyID: "k2"})
	mustDependency(t, inventory, "a1", "a2")
	data, err := inventory.Snapshot()
	if err != nil {
		t.Fatalf("Snapshot: %v", err)
	}
	for i, payload := range [][]byte{nil, []byte("not-a-crypto-inventory-snapshot"), data[:len(data)/2]} {
		if err := inventory.Restore(payload); !errors.Is(err, impl.ErrSnapshot) {
			t.Fatalf("Restore(payload %d, %d bytes) = %v, want ErrSnapshot", i, len(payload), err)
		}
		if view, ok := inventory.Asset("a1"); !ok || view.Algorithm != "rsa2048" || view.Dependencies != 1 {
			t.Fatalf("Asset(a1) after rejected payload %d = %+v/%v, want it unchanged", i, view, ok)
		}
		if got := inventory.Dependencies("a1"); !slices.Equal(got, []string{"a2"}) {
			t.Fatalf("Dependencies(a1) after rejected payload %d = %v, want the edge kept", i, got)
		}
	}
	if got := inventory.Stats().Restores; got != 0 {
		t.Fatalf("Stats().Restores = %d, want rejected payloads to leave it at 0", got)
	}
	if got := inventory.Generation(); got != 3 {
		t.Fatalf("Generation() = %d, want rejected payloads to leave it at 3", got)
	}
	if got := inventory.AssetCount(); got != 2 {
		t.Fatalf("AssetCount() = %d, want 2", got)
	}
	if err := inventory.Validate(); err != nil {
		t.Fatalf("Validate(): %v", err)
	}
}

func TestParallelRegistrationsOnDistinctAssets(t *testing.T) {
	cfg := testCBOMConfig()
	cfg.MaxAssets = 6
	inventory := impl.NewCryptoAssetInventory(cfg)
	specs := []impl.AssetSpec{
		{ID: "a1", Algorithm: "rsa2048", Kind: "cert", KeyID: "k1"},
		{ID: "a2", Algorithm: "aes256", Kind: "key", KeyID: "k2"},
		{ID: "a3", Algorithm: "rsa2048", Kind: "cert", KeyID: "k3"},
		{ID: "a4", Algorithm: "aes256", Kind: "key", KeyID: "k4"},
		{ID: "a5", Algorithm: "rsa2048", Kind: "cert", KeyID: "k5"},
		{ID: "a6", Algorithm: "aes256", Kind: "key", KeyID: "k6"},
	}
	var wg sync.WaitGroup
	failures := make(chan error, len(specs))
	for _, spec := range specs {
		wg.Add(1)
		go func(item impl.AssetSpec) {
			defer wg.Done()
			if _, err := inventory.RegisterAsset(item); err != nil {
				failures <- err
			}
		}(spec)
	}
	wg.Wait()
	close(failures)
	for err := range failures {
		t.Fatalf("RegisterAsset: %v", err)
	}
	if got := inventory.AssetCount(); got != 6 {
		t.Fatalf("AssetCount() = %d, want 6", got)
	}
	if got := inventory.AssetsByAlgorithm("rsa2048"); !slices.Equal(got, []string{"a1", "a3", "a5"}) {
		t.Fatalf("AssetsByAlgorithm(rsa2048) = %v, want three assets", got)
	}
	stats := inventory.Stats()
	if stats.Assets != 6 || stats.Rejected != 0 || stats.AssetsHeld != 6 || stats.Revision != 6 {
		t.Fatalf("Stats() = %+v, want six parallel registrations", stats)
	}
	if err := inventory.Validate(); err != nil {
		t.Fatalf("Validate(): %v", err)
	}
}
