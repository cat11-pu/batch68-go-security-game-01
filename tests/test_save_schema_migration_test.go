package task

import (
	"errors"
	"slices"
	"sync"
	"testing"

	impl "gsb/batch68-go-game-save-schema-migration"
)

func testSchemaConfig() impl.Config {
	return impl.Config{
		MaxVersions: 3,
		MaxSaves:    4,
		MaxRecords:  6,
		MaxScan:     16,
	}
}

func newSchema(t *testing.T) *impl.SaveSchemaMigration {
	t.Helper()
	return impl.NewSaveSchemaMigration(testSchemaConfig())
}

func registerVersion(t *testing.T, ledger *impl.SaveSchemaMigration, version, records int32) {
	t.Helper()
	if err := ledger.RegisterVersion(version, records); err != nil {
		t.Fatalf("RegisterVersion(%d, %d): %v", version, records, err)
	}
}

func loadSave(t *testing.T, ledger *impl.SaveSchemaMigration, save string, version int32) impl.LoadReceipt {
	t.Helper()
	receipt, err := ledger.Load(save, version)
	if err != nil {
		t.Fatalf("Load(%s, %d): %v", save, version, err)
	}
	checkScanned(t, receipt.Scanned, ledger.Config().MaxScan)
	return receipt
}

func migrateSave(t *testing.T, ledger *impl.SaveSchemaMigration, save string, target int32) impl.MigrateReceipt {
	t.Helper()
	receipt, err := ledger.Migrate(save, target)
	if err != nil {
		t.Fatalf("Migrate(%s, %d): %v", save, target, err)
	}
	if receipt.Scanned < 1 {
		t.Fatalf("Migrate(%s, %d) inspected %d entries, want at least one", save, target, receipt.Scanned)
	}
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

func TestNewSchemaReportsEmptyLedger(t *testing.T) {
	ledger := impl.NewSaveSchemaMigration(testSchemaConfig())
	if got := ledger.Config(); got != testSchemaConfig() {
		t.Fatalf("Config() = %+v, want %+v", got, testSchemaConfig())
	}
	if got := ledger.Generation(); got != 0 {
		t.Fatalf("Generation() = %d, want 0", got)
	}
	if got := ledger.VersionCount(); got != 0 {
		t.Fatalf("VersionCount() = %d, want 0", got)
	}
	if got := ledger.Versions(); len(got) != 0 {
		t.Fatalf("Versions() = %v, want none", got)
	}
	if view, ok := ledger.VersionAt(1); ok || view.Version != 0 {
		t.Fatalf("VersionAt(1) = %+v/%v, want no version", view, ok)
	}
	if got := ledger.SaveCount(); got != 0 {
		t.Fatalf("SaveCount() = %d, want 0", got)
	}
	wantStrings(t, "Saves()", ledger.Saves(), nil)
	if view, ok := ledger.Save("save-1"); ok || view.Save != "" {
		t.Fatalf("Save(save-1) = %+v/%v, want no save", view, ok)
	}
	wantStrings(t, "Records(save-1)", ledger.Records("save-1"), nil)
	if got := ledger.RecordCount("save-1"); got != 0 {
		t.Fatalf("RecordCount(save-1) = %d, want 0", got)
	}
	if view, ok := ledger.Read("save-1", "item-1"); ok || view.Record != "" {
		t.Fatalf("Read(save-1, item-1) = %+v/%v, want no record", view, ok)
	}
	if target, ok := ledger.Reference("save-1", "item-1"); ok || target != "" {
		t.Fatalf("Reference(save-1, item-1) = %q/%v, want no reference", target, ok)
	}
	if got := ledger.Chain("save-1"); len(got) != 0 {
		t.Fatalf("Chain(save-1) = %v, want none", got)
	}
	if got := ledger.Summary(); got != (impl.Summary{}) {
		t.Fatalf("Summary() = %+v, want zero shape", got)
	}
	if got := ledger.Stats(); got != (impl.Stats{}) {
		t.Fatalf("Stats() = %+v, want zero counters", got)
	}
	if got := ledger.LastLoad(); got != (impl.LoadReceipt{}) {
		t.Fatalf("LastLoad() = %+v, want zero", got)
	}
	if got := ledger.LastMigrate(); got != (impl.MigrateReceipt{}) {
		t.Fatalf("LastMigrate() = %+v, want zero", got)
	}
	if err := ledger.Validate(); err != nil {
		t.Fatalf("Validate() on an empty ledger: %v", err)
	}
}

func TestConfigureBoundsAndReconfigure(t *testing.T) {
	ledger := newSchema(t)
	registerVersion(t, ledger, 1, 3)
	registerVersion(t, ledger, 2, 3)
	loadSave(t, ledger, "save-1", 1)
	tight := testSchemaConfig()
	tight.MaxVersions = 1
	if err := ledger.Configure(tight); !errors.Is(err, impl.ErrConfig) {
		t.Fatalf("Configure below the version count = %v, want ErrConfig", err)
	}
	if got := ledger.Config(); got != testSchemaConfig() {
		t.Fatalf("Config() after a rejected configure = %+v, want the original bounds", got)
	}
	wide := impl.Config{
		MaxVersions: 5,
		MaxSaves:    6,
		MaxRecords:  8,
		MaxScan:     24,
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
		MaxVersions: 5,
		MaxSaves:    6,
		MaxRecords:  8,
		MaxScan:     0,
	}); !errors.Is(err, impl.ErrConfig) {
		t.Fatalf("Configure with a zero scan ceiling = %v, want ErrConfig", err)
	}
	if got := ledger.Config(); got != wide {
		t.Fatalf("Config() after rejected configures = %+v, want %+v", got, wide)
	}
	second := loadSave(t, ledger, "save-2", 2)
	if second.Revision != 2 || second.Records != 3 {
		t.Fatalf("Load after the wider bounds = %+v, want three records at revision 2", second)
	}
	stats := ledger.Stats()
	if stats.Loaded != 2 || stats.Rejects != 3 || stats.Saves != 2 || stats.Revision != 2 {
		t.Fatalf("Stats() = %+v, want two loads and three rejections", stats)
	}
	if got := ledger.Generation(); got != 2 {
		t.Fatalf("Generation() = %d, want 2", got)
	}
	if err := ledger.Validate(); err != nil {
		t.Fatalf("Validate(): %v", err)
	}
}

func TestRegisterVersionChain(t *testing.T) {
	ledger := newSchema(t)
	registerVersion(t, ledger, 1, 3)
	if err := ledger.RegisterVersion(1, 3); !errors.Is(err, impl.ErrDuplicateVersion) {
		t.Fatalf("repeated RegisterVersion = %v, want ErrDuplicateVersion", err)
	}
	if err := ledger.RegisterVersion(3, 3); !errors.Is(err, impl.ErrVersionOrder) {
		t.Fatalf("RegisterVersion past the next step = %v, want ErrVersionOrder", err)
	}
	if err := ledger.RegisterVersion(0, 3); !errors.Is(err, impl.ErrArgument) {
		t.Fatalf("RegisterVersion at version zero = %v, want ErrArgument", err)
	}
	if err := ledger.RegisterVersion(2, 0); !errors.Is(err, impl.ErrArgument) {
		t.Fatalf("RegisterVersion with zero records = %v, want ErrArgument", err)
	}
	registerVersion(t, ledger, 2, 3)
	registerVersion(t, ledger, 3, 4)
	if err := ledger.RegisterVersion(4, 3); !errors.Is(err, impl.ErrVersionLimit) {
		t.Fatalf("RegisterVersion past the chain capacity = %v, want ErrVersionLimit", err)
	}
	if got := ledger.VersionCount(); got != 3 {
		t.Fatalf("VersionCount() = %d, want 3", got)
	}
	want := []impl.VersionView{
		{Version: 1, Records: 3},
		{Version: 2, Records: 3},
		{Version: 3, Records: 4},
	}
	if got := ledger.Versions(); !slices.Equal(got, want) {
		t.Fatalf("Versions() = %+v, want %+v", got, want)
	}
	if view, ok := ledger.VersionAt(2); !ok || view != (impl.VersionView{Version: 2, Records: 3}) {
		t.Fatalf("VersionAt(2) = %+v/%v, want the second version", view, ok)
	}
	if view, ok := ledger.VersionAt(9); ok || view.Version != 0 {
		t.Fatalf("VersionAt(9) = %+v/%v, want no version", view, ok)
	}
	if got := ledger.Generation(); got != 0 {
		t.Fatalf("Generation() = %d, want declarations to leave it at 0", got)
	}
	if got := ledger.Stats().Rejects; got != 5 {
		t.Fatalf("Stats().Rejects = %d, want 5", got)
	}
	if got := ledger.Summary(); got != (impl.Summary{Versions: 3}) {
		t.Fatalf("Summary() = %+v, want three versions", got)
	}
	if err := ledger.Validate(); err != nil {
		t.Fatalf("Validate(): %v", err)
	}
}

func TestLoadSeedsRecords(t *testing.T) {
	ledger := newSchema(t)
	registerVersion(t, ledger, 1, 3)
	receipt := loadSave(t, ledger, "save-1", 1)
	if receipt != (impl.LoadReceipt{Save: "save-1", Version: 1, Records: 3, Scanned: receipt.Scanned, Revision: 1}) {
		t.Fatalf("Load(save-1, 1) = %+v, want three records at revision 1", receipt)
	}
	if view, ok := ledger.Save("save-1"); !ok || view != (impl.SaveView{
		Save: "save-1", Version: 1, Generation: 1, Records: 3, Revision: 1,
	}) {
		t.Fatalf("Save(save-1) = %+v/%v, want the first numbering generation", view, ok)
	}
	wantStrings(t, "Records(save-1)", ledger.Records("save-1"), []string{"item-1", "item-2", "item-3"})
	if got := ledger.RecordCount("save-1"); got != 3 {
		t.Fatalf("RecordCount(save-1) = %d, want 3", got)
	}
	if view, ok := ledger.Read("save-1", "item-2"); !ok || view != (impl.RecordView{
		Save: "save-1", Record: "item-2", Value: 201, Version: 1, Generation: 1, Reference: "item-3",
	}) {
		t.Fatalf("Read(save-1, item-2) = %+v/%v, want the filled record", view, ok)
	}
	if view, ok := ledger.Read("save-1", "item-3"); !ok || view.Reference != "" {
		t.Fatalf("Read(save-1, item-3) = %+v/%v, want the last record without a reference", view, ok)
	}
	if got := ledger.Chain("save-1"); !slices.Equal(got, []int32{1}) {
		t.Fatalf("Chain(save-1) = %v, want the single loaded version", got)
	}
	if view, ok := ledger.VersionAt(1); !ok || view.Saves != 1 {
		t.Fatalf("VersionAt(1) = %+v/%v, want one save on the version", view, ok)
	}
	if got := ledger.Summary(); got != (impl.Summary{
		Versions: 1, Saves: 1, Records: 3, Migrations: 0, Revision: 1,
	}) {
		t.Fatalf("Summary() = %+v, want one save over three records", got)
	}
	if err := ledger.Validate(); err != nil {
		t.Fatalf("Validate(): %v", err)
	}
}

func TestMigrateRenumbersRecords(t *testing.T) {
	ledger := newSchema(t)
	registerVersion(t, ledger, 1, 3)
	registerVersion(t, ledger, 2, 3)
	registerVersion(t, ledger, 3, 3)
	loadSave(t, ledger, "save-1", 1)
	first := migrateSave(t, ledger, "save-1", 2)
	if first != (impl.MigrateReceipt{
		Save: "save-1", From: 1, To: 2, Records: 3, Renumbered: 3, Scanned: first.Scanned, Revision: 2,
	}) {
		t.Fatalf("Migrate(save-1, 2) = %+v, want three records renumbered at revision 2", first)
	}
	wantStrings(t, "Records(save-1)", ledger.Records("save-1"), []string{"item-1@v2", "item-2@v2", "item-3@v2"})
	if view, ok := ledger.Read("save-1", "item-2@v2"); !ok || view.Record != "item-2@v2" || view.Value != 202 || view.Version != 2 || view.Generation != 2 {
		t.Fatalf("Read(save-1, item-2@v2) = %+v/%v, want the upgraded record under the new numbering", view, ok)
	}
	if view, ok := ledger.Save("save-1"); !ok || view != (impl.SaveView{
		Save: "save-1", Version: 2, Generation: 2, Records: 3, Revision: 2,
	}) {
		t.Fatalf("Save(save-1) = %+v/%v, want the second numbering generation", view, ok)
	}
	second := migrateSave(t, ledger, "save-1", 3)
	if second.From != 2 || second.To != 3 || second.Revision != 3 {
		t.Fatalf("Migrate(save-1, 3) = %+v, want the third generation", second)
	}
	wantStrings(t, "Records(save-1)", ledger.Records("save-1"), []string{"item-1@v3", "item-2@v3", "item-3@v3"})
	if view, ok := ledger.Read("save-1", "item-1@v3"); !ok || view.Value != 103 || view.Generation != 3 {
		t.Fatalf("Read(save-1, item-1@v3) = %+v/%v, want the value of the third version", view, ok)
	}
	if got := ledger.Chain("save-1"); !slices.Equal(got, []int32{1, 2, 3}) {
		t.Fatalf("Chain(save-1) = %v, want the whole lineage", got)
	}
	if got := ledger.Summary(); got != (impl.Summary{
		Versions: 3, Saves: 1, Records: 3, Migrations: 2, Revision: 3,
	}) {
		t.Fatalf("Summary() = %+v, want two upgrade steps", got)
	}
	if got := ledger.Stats().Migrated; got != 2 {
		t.Fatalf("Stats().Migrated = %d, want 2", got)
	}
	if err := ledger.Validate(); err != nil {
		t.Fatalf("Validate(): %v", err)
	}
}

func TestMigrateFillsRecordsOfTheNewVersion(t *testing.T) {
	ledger := newSchema(t)
	registerVersion(t, ledger, 1, 2)
	registerVersion(t, ledger, 2, 4)
	loadSave(t, ledger, "save-1", 1)
	receipt := migrateSave(t, ledger, "save-1", 2)
	if receipt.Records != 4 || receipt.Renumbered != 4 {
		t.Fatalf("Migrate(save-1, 2) = %+v, want four records filled in", receipt)
	}
	if got := ledger.RecordCount("save-1"); got != 4 {
		t.Fatalf("RecordCount(save-1) = %d, want 4", got)
	}
	wantStrings(t, "Records(save-1)", ledger.Records("save-1"), []string{
		"item-1@v2", "item-2@v2", "item-3@v2", "item-4@v2",
	})
	if view, ok := ledger.Read("save-1", "item-3@v2"); !ok || view.Record != "item-3@v2" || view.Value != 302 || view.Generation != 2 {
		t.Fatalf("Read(save-1, item-3@v2) = %+v/%v, want the record added by the new version", view, ok)
	}
	if view, ok := ledger.Read("save-1", "item-4@v2"); !ok || view.Value != 402 || view.Reference != "" {
		t.Fatalf("Read(save-1, item-4@v2) = %+v/%v, want the last record without a reference", view, ok)
	}
	if view, ok := ledger.Save("save-1"); !ok || view.Records != 4 || view.Generation != 2 {
		t.Fatalf("Save(save-1) = %+v/%v, want four records in the second generation", view, ok)
	}
	if err := ledger.Validate(); err != nil {
		t.Fatalf("Validate(): %v", err)
	}
}

func TestReferenceFollowsRecordOrder(t *testing.T) {
	ledger := newSchema(t)
	registerVersion(t, ledger, 1, 3)
	loadSave(t, ledger, "save-1", 1)
	if target, ok := ledger.Reference("save-1", "item-1"); !ok || target != "item-2" {
		t.Fatalf("Reference(save-1, item-1) = %q/%v, want the next record", target, ok)
	}
	if target, ok := ledger.Reference("save-1", "item-2"); !ok || target != "item-3" {
		t.Fatalf("Reference(save-1, item-2) = %q/%v, want the next record", target, ok)
	}
	if target, ok := ledger.Reference("save-1", "item-3"); !ok || target != "" {
		t.Fatalf("Reference(save-1, item-3) = %q/%v, want no target for the last record", target, ok)
	}
	if target, ok := ledger.Reference("save-1", "item-9"); ok || target != "" {
		t.Fatalf("Reference(save-1, item-9) = %q/%v, want no record", target, ok)
	}
	if target, ok := ledger.Reference("save-9", "item-1"); ok || target != "" {
		t.Fatalf("Reference(save-9, item-1) = %q/%v, want no save", target, ok)
	}
	if got := ledger.Stats().Scanned; got < 1 || got > ledger.Config().MaxScan {
		t.Fatalf("Stats().Scanned = %d, want between 1 and %d", got, ledger.Config().MaxScan)
	}
	if err := ledger.Validate(); err != nil {
		t.Fatalf("Validate(): %v", err)
	}
}

func TestRejectUnknownAndDuplicateArguments(t *testing.T) {
	ledger := newSchema(t)
	registerVersion(t, ledger, 1, 2)
	if _, err := ledger.Load("", 1); !errors.Is(err, impl.ErrArgument) {
		t.Fatalf("Load with an empty identifier = %v, want ErrArgument", err)
	}
	if _, err := ledger.Load("save-1", 9); !errors.Is(err, impl.ErrUnknownVersion) {
		t.Fatalf("Load at an undeclared version = %v, want ErrUnknownVersion", err)
	}
	loadSave(t, ledger, "save-1", 1)
	if _, err := ledger.Load("save-1", 1); !errors.Is(err, impl.ErrDuplicateSave) {
		t.Fatalf("repeated Load = %v, want ErrDuplicateSave", err)
	}
	if view, ok := ledger.Read("", "item-1"); ok || view.Record != "" {
		t.Fatalf("Read with an empty save = %+v/%v, want no record", view, ok)
	}
	if view, ok := ledger.Read("save-1", ""); ok || view.Record != "" {
		t.Fatalf("Read with an empty record = %+v/%v, want no record", view, ok)
	}
	if view, ok := ledger.Read("save-9", "item-1"); ok || view.Record != "" {
		t.Fatalf("Read in an unknown save = %+v/%v, want no record", view, ok)
	}
	if got := ledger.Stats().Rejects; got != 3 {
		t.Fatalf("Stats().Rejects = %d, want 3", got)
	}
	if got := ledger.Generation(); got != 1 {
		t.Fatalf("Generation() = %d, want rejected calls to leave it at 1", got)
	}
	if err := ledger.Validate(); err != nil {
		t.Fatalf("Validate(): %v", err)
	}
}

func TestRejectInvalidMigrationSteps(t *testing.T) {
	ledger := newSchema(t)
	registerVersion(t, ledger, 1, 3)
	registerVersion(t, ledger, 2, 3)
	registerVersion(t, ledger, 3, 3)
	loadSave(t, ledger, "save-1", 1)
	if _, err := ledger.Migrate("ghost", 2); !errors.Is(err, impl.ErrUnknownSave) {
		t.Fatalf("Migrate of an unknown save = %v, want ErrUnknownSave", err)
	}
	if _, err := ledger.Migrate("save-1", 9); !errors.Is(err, impl.ErrUnknownVersion) {
		t.Fatalf("Migrate to an undeclared version = %v, want ErrUnknownVersion", err)
	}
	if _, err := ledger.Migrate("save-1", 1); !errors.Is(err, impl.ErrVersionOrder) {
		t.Fatalf("Migrate to the current version = %v, want ErrVersionOrder", err)
	}
	if _, err := ledger.Migrate("save-1", 0); !errors.Is(err, impl.ErrArgument) {
		t.Fatalf("Migrate to version zero = %v, want ErrArgument", err)
	}
	if view, ok := ledger.Save("save-1"); !ok || view.Version != 1 || view.Generation != 1 {
		t.Fatalf("Save(save-1) after the rejections = %+v/%v, want it left at the loaded version", view, ok)
	}
	wantStrings(t, "Records(save-1)", ledger.Records("save-1"), []string{"item-1", "item-2", "item-3"})
	if got := ledger.Stats().Rejects; got != 4 {
		t.Fatalf("Stats().Rejects = %d, want 4", got)
	}
	if got := ledger.Generation(); got != 1 {
		t.Fatalf("Generation() = %d, want 1", got)
	}
	if err := ledger.Validate(); err != nil {
		t.Fatalf("Validate(): %v", err)
	}
}

func TestDropRemovesSaveAndRecords(t *testing.T) {
	ledger := newSchema(t)
	registerVersion(t, ledger, 1, 3)
	loadSave(t, ledger, "save-1", 1)
	if err := ledger.Drop("save-1"); err != nil {
		t.Fatalf("Drop(save-1): %v", err)
	}
	if _, ok := ledger.Save("save-1"); ok {
		t.Fatalf("Save(save-1) = found, want it dropped")
	}
	wantStrings(t, "Saves()", ledger.Saves(), nil)
	if got := ledger.RecordCount("save-1"); got != 0 {
		t.Fatalf("RecordCount(save-1) = %d, want 0", got)
	}
	if err := ledger.Drop("save-1"); !errors.Is(err, impl.ErrUnknownSave) {
		t.Fatalf("repeated Drop = %v, want ErrUnknownSave", err)
	}
	if err := ledger.Drop(""); !errors.Is(err, impl.ErrArgument) {
		t.Fatalf("Drop with an empty identifier = %v, want ErrArgument", err)
	}
	if got := ledger.Summary(); got != (impl.Summary{Versions: 1, Revision: 2}) {
		t.Fatalf("Summary() = %+v, want the save removed at revision 2", got)
	}
	if got := ledger.Stats().Dropped; got != 1 {
		t.Fatalf("Stats().Dropped = %d, want 1", got)
	}
	if err := ledger.Validate(); err != nil {
		t.Fatalf("Validate(): %v", err)
	}
}

func TestVersionAndSaveQuotas(t *testing.T) {
	cfg := impl.Config{
		MaxVersions: 2,
		MaxSaves:    2,
		MaxRecords:  6,
		MaxScan:     16,
	}
	ledger := impl.NewSaveSchemaMigration(cfg)
	registerVersion(t, ledger, 1, 2)
	registerVersion(t, ledger, 2, 2)
	if err := ledger.RegisterVersion(3, 2); !errors.Is(err, impl.ErrVersionLimit) {
		t.Fatalf("RegisterVersion past the chain capacity = %v, want ErrVersionLimit", err)
	}
	loadSave(t, ledger, "save-1", 1)
	loadSave(t, ledger, "save-2", 2)
	if _, err := ledger.Load("save-3", 1); !errors.Is(err, impl.ErrSaveLimit) {
		t.Fatalf("Load past the save capacity = %v, want ErrSaveLimit", err)
	}
	stats := ledger.Stats()
	if stats.Loaded != 2 || stats.Rejects != 2 || stats.Saves != 2 || stats.Records != 4 {
		t.Fatalf("Stats() = %+v, want two loads over two versions and two rejections", stats)
	}
	if got := ledger.Summary(); got != (impl.Summary{
		Versions: 2, Saves: 2, Records: 4, Migrations: 0, Revision: 2,
	}) {
		t.Fatalf("Summary() = %+v, want four records over two saves", got)
	}
	if err := ledger.Validate(); err != nil {
		t.Fatalf("Validate(): %v", err)
	}
}

func TestRecordQuotaAndScanBudget(t *testing.T) {
	cfg := impl.Config{
		MaxVersions: 2,
		MaxSaves:    3,
		MaxRecords:  3,
		MaxScan:     16,
	}
	ledger := impl.NewSaveSchemaMigration(cfg)
	registerVersion(t, ledger, 1, 2)
	registerVersion(t, ledger, 2, 4)
	loadSave(t, ledger, "save-1", 1)
	if _, err := ledger.Migrate("save-1", 2); !errors.Is(err, impl.ErrRecordLimit) {
		t.Fatalf("Migrate past the record capacity = %v, want ErrRecordLimit", err)
	}
	if view, ok := ledger.Save("save-1"); !ok || view.Version != 1 || view.Generation != 1 {
		t.Fatalf("Save(save-1) after the rejected migrate = %+v/%v, want the loaded generation", view, ok)
	}
	wantStrings(t, "Records(save-1)", ledger.Records("save-1"), []string{"item-1", "item-2"})
	wider := cfg
	wider.MaxRecords = 4
	if err := ledger.Configure(wider); err != nil {
		t.Fatalf("Configure(%+v): %v", wider, err)
	}
	receipt := migrateSave(t, ledger, "save-1", 2)
	if receipt.Records != 4 || receipt.Renumbered != 4 {
		t.Fatalf("Migrate after the wider ceiling = %+v, want four records", receipt)
	}
	if view, ok := ledger.Read("save-1", "item-2@v2"); !ok || view.Value != 202 {
		t.Fatalf("Read(save-1, item-2@v2) = %+v/%v, want the upgraded value", view, ok)
	}
	stats := ledger.Stats()
	if stats.Migrated != 1 || stats.Rejects != 1 || stats.Records != 4 {
		t.Fatalf("Stats() = %+v, want one migration and one rejection", stats)
	}
	if stats.Scanned < 1 || stats.Scanned > ledger.Config().MaxScan {
		t.Fatalf("Stats().Scanned = %d, want between 1 and %d", stats.Scanned, ledger.Config().MaxScan)
	}
	if err := ledger.Validate(); err != nil {
		t.Fatalf("Validate(): %v", err)
	}
}

func TestSnapshotRoundTripKeepsNumbering(t *testing.T) {
	source := newSchema(t)
	registerVersion(t, source, 1, 3)
	registerVersion(t, source, 2, 3)
	registerVersion(t, source, 3, 3)
	loadSave(t, source, "save-1", 1)
	migrateSave(t, source, "save-1", 2)
	migrateSave(t, source, "save-1", 3)
	data, err := source.Snapshot()
	if err != nil {
		t.Fatalf("Snapshot: %v", err)
	}
	if len(data) < 2 {
		t.Fatalf("Snapshot returned %d bytes, want a complete payload", len(data))
	}
	fresh := impl.NewSaveSchemaMigration(impl.Config{
		MaxVersions: 8,
		MaxSaves:    10,
		MaxRecords:  20,
		MaxScan:     64,
	})
	if err := fresh.Restore(data); err != nil {
		t.Fatalf("Restore: %v", err)
	}
	if got := fresh.Config(); got != testSchemaConfig() {
		t.Fatalf("Config() after restore = %+v, want the snapshot bounds %+v", got, testSchemaConfig())
	}
	if got := fresh.Generation(); got != source.Generation() {
		t.Fatalf("Generation() after restore = %d, want %d", got, source.Generation())
	}
	if view, ok := fresh.Save("save-1"); !ok || view != (impl.SaveView{
		Save: "save-1", Version: 3, Generation: 3, Records: 3, Revision: 3,
	}) {
		t.Fatalf("Save(save-1) after restore = %+v/%v, want the third generation", view, ok)
	}
	wantStrings(t, "Records(save-1)", fresh.Records("save-1"), []string{"item-1@v3", "item-2@v3", "item-3@v3"})
	if view, ok := fresh.Read("save-1", "item-2@v3"); !ok || view.Record != "item-2@v3" || view.Value != 203 || view.Version != 3 || view.Generation != 3 {
		t.Fatalf("Read(save-1, item-2@v3) after restore = %+v/%v, want the upgraded record", view, ok)
	}
	if got := fresh.Chain("save-1"); !slices.Equal(got, []int32{1, 2, 3}) {
		t.Fatalf("Chain(save-1) after restore = %v, want the whole lineage", got)
	}
	second := loadSave(t, fresh, "save-2", 1)
	if second.Revision != 4 || second.Records != 3 {
		t.Fatalf("Load after restore = %+v, want three records at revision 4", second)
	}
	migrated := migrateSave(t, fresh, "save-2", 2)
	if migrated.Revision != 5 || migrated.To != 2 {
		t.Fatalf("Migrate after restore = %+v, want the next step at revision 5", migrated)
	}
	if got := fresh.Stats().Restores; got != 1 {
		t.Fatalf("Stats().Restores = %d, want 1", got)
	}
	if err := fresh.Validate(); err != nil {
		t.Fatalf("Validate(): %v", err)
	}
}

func TestRejectMalformedSnapshots(t *testing.T) {
	source := newSchema(t)
	registerVersion(t, source, 1, 2)
	loadSave(t, source, "save-1", 1)
	data, err := source.Snapshot()
	if err != nil {
		t.Fatalf("Snapshot: %v", err)
	}
	fresh := newSchema(t)
	if err := fresh.Restore(data); err != nil {
		t.Fatalf("Restore: %v", err)
	}
	revision := fresh.Generation()
	for i, payload := range [][]byte{nil, []byte("not-a-schema-snapshot"), data[:len(data)/2]} {
		if err := fresh.Restore(payload); !errors.Is(err, impl.ErrSnapshot) {
			t.Fatalf("Restore(payload %d, %d bytes) = %v, want ErrSnapshot", i, len(payload), err)
		}
		if view, ok := fresh.Read("save-1", "item-1"); !ok || view.Value != 101 {
			t.Fatalf("Read(save-1, item-1) after rejected payload %d = %+v/%v, want it unchanged", i, view, ok)
		}
		if got := fresh.Generation(); got != revision {
			t.Fatalf("Generation() after rejected payload %d = %d, want %d", i, got, revision)
		}
	}
	if got := fresh.Stats().Restores; got != 1 {
		t.Fatalf("Stats().Restores = %d, want rejected payloads to leave it at 1", got)
	}
	if err := fresh.Validate(); err != nil {
		t.Fatalf("Validate(): %v", err)
	}
}

func TestParallelLoadsOnDistinctSaves(t *testing.T) {
	ledger := newSchema(t)
	registerVersion(t, ledger, 1, 3)
	saves := []string{"save-1", "save-2", "save-3", "save-4"}
	var wg sync.WaitGroup
	failures := make(chan error, len(saves))
	for _, save := range saves {
		wg.Add(1)
		go func(save string) {
			defer wg.Done()
			if _, err := ledger.Load(save, 1); err != nil {
				failures <- err
			}
		}(save)
	}
	wg.Wait()
	close(failures)
	for err := range failures {
		t.Fatalf("Load: %v", err)
	}
	wantStrings(t, "Saves()", ledger.Saves(), saves)
	for _, save := range saves {
		view, ok := ledger.Save(save)
		if !ok || view.Version != 1 || view.Generation != 1 || view.Records != 3 {
			t.Fatalf("Save(%s) = %+v/%v, want three records in the first generation", save, view, ok)
		}
		if got := ledger.RecordCount(save); got != 3 {
			t.Fatalf("RecordCount(%s) = %d, want 3", save, got)
		}
	}
	stats := ledger.Stats()
	if stats.Loaded != int64(len(saves)) || stats.Rejects != 0 || stats.Saves != len(saves) || stats.Records != 12 {
		t.Fatalf("Stats() = %+v, want four saves over twelve records", stats)
	}
	if got := ledger.Generation(); got != 4 {
		t.Fatalf("Generation() = %d, want 4", got)
	}
	if err := ledger.Validate(); err != nil {
		t.Fatalf("Validate(): %v", err)
	}
}
