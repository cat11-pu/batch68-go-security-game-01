package task

import (
	"errors"
	"slices"
	"sync"
	"testing"

	impl "gsb/batch68-go-game-server-transfer"
)

func testTransferConfig() impl.Config {
	return impl.Config{
		MaxCharacters: 6,
		MaxServers:    3,
		MaxLeases:     8,
		MaxScan:       16,
	}
}

func newTransfer(t *testing.T) *impl.ServerTransfer {
	t.Helper()
	return impl.NewServerTransfer(testTransferConfig())
}

func registerServer(t *testing.T, ledger *impl.ServerTransfer, server string) {
	t.Helper()
	if err := ledger.RegisterServer(server); err != nil {
		t.Fatalf("RegisterServer(%s): %v", server, err)
	}
}

func createCharacter(t *testing.T, ledger *impl.ServerTransfer, character, server string) impl.CharacterView {
	t.Helper()
	view, err := ledger.CreateCharacter(character, server)
	if err != nil {
		t.Fatalf("CreateCharacter(%s, %s): %v", character, server, err)
	}
	return view
}

func exportCharacter(t *testing.T, ledger *impl.ServerTransfer, character, from string) impl.ExportReceipt {
	t.Helper()
	receipt, err := ledger.Export(character, from)
	if err != nil {
		t.Fatalf("Export(%s, %s): %v", character, from, err)
	}
	checkScanned(t, receipt.Scanned, ledger.Config().MaxScan)
	return receipt
}

func importCharacter(t *testing.T, ledger *impl.ServerTransfer, character, to string) impl.ImportReceipt {
	t.Helper()
	receipt, err := ledger.Import(character, to)
	if err != nil {
		t.Fatalf("Import(%s, %s): %v", character, to, err)
	}
	checkScanned(t, receipt.Scanned, ledger.Config().MaxScan)
	return receipt
}

func sealServer(t *testing.T, ledger *impl.ServerTransfer, server string) impl.SealReport {
	t.Helper()
	report, err := ledger.Seal(server)
	if err != nil {
		t.Fatalf("Seal(%s): %v", server, err)
	}
	checkScanned(t, report.Scanned, ledger.Config().MaxScan)
	return report
}

func writeValue(t *testing.T, ledger *impl.ServerTransfer, character, server string, value int64) impl.WriteReceipt {
	t.Helper()
	receipt, err := ledger.Write(character, server, value)
	if err != nil {
		t.Fatalf("Write(%s, %s, %d): %v", character, server, value, err)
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

func TestNewTransferReportsEmptyLedger(t *testing.T) {
	ledger := impl.NewServerTransfer(testTransferConfig())
	if got := ledger.Config(); got != testTransferConfig() {
		t.Fatalf("Config() = %+v, want %+v", got, testTransferConfig())
	}
	if got := ledger.Generation(); got != 0 {
		t.Fatalf("Generation() = %d, want 0", got)
	}
	if got := ledger.ServerCount(); got != 0 {
		t.Fatalf("ServerCount() = %d, want 0", got)
	}
	wantStrings(t, "Servers()", ledger.Servers(), nil)
	if view, ok := ledger.Server("s-1"); ok || view.Server != "" {
		t.Fatalf("Server(s-1) = %+v/%v, want no server", view, ok)
	}
	if view, ok := ledger.Character("char-1"); ok || view.Character != "" {
		t.Fatalf("Character(char-1) = %+v/%v, want no character", view, ok)
	}
	wantStrings(t, "Characters()", ledger.Characters(), nil)
	wantStrings(t, "ServerCharacters(s-1)", ledger.ServerCharacters("s-1"), nil)
	wantStrings(t, "ServerLeases(s-1)", ledger.ServerLeases("s-1"), nil)
	if view, ok := ledger.Lease("char-1", "s-1"); ok || view.Character != "" {
		t.Fatalf("Lease(char-1, s-1) = %+v/%v, want no lease", view, ok)
	}
	if value, ok := ledger.Value("char-1"); ok || value != 0 {
		t.Fatalf("Value(char-1) = %d/%v, want no value", value, ok)
	}
	if view, ok := ledger.Migration("char-1"); ok || view.Character != "" {
		t.Fatalf("Migration(char-1) = %+v/%v, want no transfer", view, ok)
	}
	if got := ledger.Migrations(); len(got) != 0 {
		t.Fatalf("Migrations() = %v, want none", got)
	}
	if got := ledger.Summary(); got != (impl.Summary{}) {
		t.Fatalf("Summary() = %+v, want zero shape", got)
	}
	if got := ledger.Stats(); got != (impl.Stats{}) {
		t.Fatalf("Stats() = %+v, want zero counters", got)
	}
	if got := ledger.LastExport(); got != (impl.ExportReceipt{}) {
		t.Fatalf("LastExport() = %+v, want zero", got)
	}
	if got := ledger.LastImport(); got != (impl.ImportReceipt{}) {
		t.Fatalf("LastImport() = %+v, want zero", got)
	}
	if got := ledger.LastSeal(); got != (impl.SealReport{}) {
		t.Fatalf("LastSeal() = %+v, want zero", got)
	}
	if got := ledger.LastWrite(); got != (impl.WriteReceipt{}) {
		t.Fatalf("LastWrite() = %+v, want zero", got)
	}
	if err := ledger.Validate(); err != nil {
		t.Fatalf("Validate() on an empty ledger: %v", err)
	}
}

func TestConfigureBoundsAndReconfigure(t *testing.T) {
	ledger := newTransfer(t)
	registerServer(t, ledger, "s-1")
	registerServer(t, ledger, "s-2")
	createCharacter(t, ledger, "char-1", "s-1")
	createCharacter(t, ledger, "char-2", "s-1")
	tightCharacters := testTransferConfig()
	tightCharacters.MaxCharacters = 1
	if err := ledger.Configure(tightCharacters); !errors.Is(err, impl.ErrConfig) {
		t.Fatalf("Configure below the character count = %v, want ErrConfig", err)
	}
	tightLeases := testTransferConfig()
	tightLeases.MaxLeases = 1
	if err := ledger.Configure(tightLeases); !errors.Is(err, impl.ErrConfig) {
		t.Fatalf("Configure below the lease count = %v, want ErrConfig", err)
	}
	wide := impl.Config{
		MaxCharacters: 9,
		MaxServers:    4,
		MaxLeases:     12,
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
		MaxCharacters: 9,
		MaxServers:    4,
		MaxLeases:     12,
		MaxScan:       -1,
	}); !errors.Is(err, impl.ErrConfig) {
		t.Fatalf("Configure with a negative scan ceiling = %v, want ErrConfig", err)
	}
	if got := ledger.Config(); got != wide {
		t.Fatalf("Config() after rejected configures = %+v, want %+v", got, wide)
	}
	created := createCharacter(t, ledger, "char-3", "s-2")
	if created.Revision != 3 {
		t.Fatalf("CreateCharacter after the wider bounds = %+v, want revision 3", created)
	}
	stats := ledger.Stats()
	if stats.Created != 3 || stats.Rejects != 4 || stats.Characters != 3 || stats.Revision != 3 {
		t.Fatalf("Stats() = %+v, want three creations and four rejections", stats)
	}
	if got := ledger.Generation(); got != 3 {
		t.Fatalf("Generation() = %d, want 3", got)
	}
	if err := ledger.Validate(); err != nil {
		t.Fatalf("Validate(): %v", err)
	}
}

func TestRegisterServerTable(t *testing.T) {
	ledger := newTransfer(t)
	registerServer(t, ledger, "s-1")
	if err := ledger.RegisterServer("s-1"); !errors.Is(err, impl.ErrDuplicateServer) {
		t.Fatalf("repeated RegisterServer = %v, want ErrDuplicateServer", err)
	}
	if err := ledger.RegisterServer(""); !errors.Is(err, impl.ErrArgument) {
		t.Fatalf("RegisterServer with an empty name = %v, want ErrArgument", err)
	}
	registerServer(t, ledger, "s-2")
	registerServer(t, ledger, "s-3")
	if err := ledger.RegisterServer("s-4"); !errors.Is(err, impl.ErrServerLimit) {
		t.Fatalf("RegisterServer past the server capacity = %v, want ErrServerLimit", err)
	}
	if got := ledger.ServerCount(); got != 3 {
		t.Fatalf("ServerCount() = %d, want 3", got)
	}
	wantStrings(t, "Servers()", ledger.Servers(), []string{"s-1", "s-2", "s-3"})
	if view, ok := ledger.Server("s-1"); !ok || view != (impl.ServerView{Server: "s-1"}) {
		t.Fatalf("Server(s-1) = %+v/%v, want an empty registered server", view, ok)
	}
	if got := ledger.Generation(); got != 0 {
		t.Fatalf("Generation() = %d, want declarations to leave it at 0", got)
	}
	if got := ledger.Stats().Rejects; got != 3 {
		t.Fatalf("Stats().Rejects = %d, want 3", got)
	}
	if got := ledger.Summary(); got != (impl.Summary{Servers: 3}) {
		t.Fatalf("Summary() = %+v, want three servers", got)
	}
	if err := ledger.Validate(); err != nil {
		t.Fatalf("Validate(): %v", err)
	}
}

func TestCreateCharacterSeedsLease(t *testing.T) {
	ledger := newTransfer(t)
	registerServer(t, ledger, "s-1")
	registerServer(t, ledger, "s-2")
	created := createCharacter(t, ledger, "char-1", "s-1")
	if created != (impl.CharacterView{
		Character: "char-1", Home: "s-1", Server: "s-1", Identity: "char-1", Exported: false, Value: 0, Revision: 1,
	}) {
		t.Fatalf("CreateCharacter(char-1) = %+v, want a fresh character at revision 1", created)
	}
	if got := ledger.Generation(); got != 1 {
		t.Fatalf("Generation() = %d, want 1", got)
	}
	wantStrings(t, "Characters()", ledger.Characters(), []string{"char-1"})
	wantStrings(t, "ServerCharacters(s-1)", ledger.ServerCharacters("s-1"), []string{"char-1"})
	wantStrings(t, "ServerLeases(s-1)", ledger.ServerLeases("s-1"), []string{"char-1"})
	if view, ok := ledger.Lease("char-1", "s-1"); !ok || view != (impl.LeaseView{
		Character: "char-1", Server: "s-1", Generation: 1, Writes: 0, Value: 0, Active: true,
	}) {
		t.Fatalf("Lease(char-1, s-1) = %+v/%v, want the first lease", view, ok)
	}
	written := writeValue(t, ledger, "char-1", "s-1", 42)
	if written != (impl.WriteReceipt{
		Character: "char-1", Server: "s-1", Value: 42, Lease: 1, Scanned: written.Scanned, Revision: 2,
	}) {
		t.Fatalf("Write(char-1, s-1, 42) = %+v, want the value on the first lease", written)
	}
	if value, ok := ledger.Value("char-1"); !ok || value != 42 {
		t.Fatalf("Value(char-1) = %d/%v, want 42", value, ok)
	}
	if view, ok := ledger.Character("char-1"); !ok || view.Value != 42 || view.Server != "s-1" {
		t.Fatalf("Character(char-1) = %+v/%v, want the written value", view, ok)
	}
	if view, ok := ledger.Lease("char-1", "s-1"); !ok || view.Writes != 1 || view.Value != 42 {
		t.Fatalf("Lease(char-1, s-1) = %+v/%v, want one write of 42", view, ok)
	}
	if view, ok := ledger.Server("s-1"); !ok || view != (impl.ServerView{Server: "s-1", Characters: 1, Leases: 1, Revision: 0}) {
		t.Fatalf("Server(s-1) = %+v/%v, want one character and one lease", view, ok)
	}
	second := createCharacter(t, ledger, "char-2", "s-2")
	if second.Revision != 3 {
		t.Fatalf("CreateCharacter(char-2) = %+v, want revision 3", second)
	}
	if got := ledger.Summary(); got != (impl.Summary{
		Characters: 2, Servers: 2, Leases: 2, Migrations: 0, Exported: 0, Sealed: 0, Revision: 3,
	}) {
		t.Fatalf("Summary() = %+v, want two characters over two servers", got)
	}
	if err := ledger.Validate(); err != nil {
		t.Fatalf("Validate(): %v", err)
	}
}

func TestExportImportMovesCharacter(t *testing.T) {
	ledger := newTransfer(t)
	registerServer(t, ledger, "s-1")
	registerServer(t, ledger, "s-2")
	createCharacter(t, ledger, "char-1", "s-1")
	writeValue(t, ledger, "char-1", "s-1", 10)
	exported := exportCharacter(t, ledger, "char-1", "s-1")
	if exported != (impl.ExportReceipt{Character: "char-1", From: "s-1", Exported: true, Scanned: exported.Scanned, Revision: 3}) {
		t.Fatalf("Export(char-1, s-1) = %+v, want the character detached at revision 3", exported)
	}
	if view, ok := ledger.Character("char-1"); !ok || !view.Exported || view.Server != "s-1" {
		t.Fatalf("Character(char-1) after the export = %+v/%v, want it still held by s-1", view, ok)
	}
	imported := importCharacter(t, ledger, "char-1", "s-2")
	if imported != (impl.ImportReceipt{
		Character: "char-1", From: "s-1", To: "s-2", Identity: "char-1@s-2", Generation: 1, Migrations: 1, Scanned: imported.Scanned, Revision: 4,
	}) {
		t.Fatalf("Import(char-1, s-2) = %+v, want the new identity at revision 4", imported)
	}
	if view, ok := ledger.Character("char-1"); !ok || view != (impl.CharacterView{
		Character: "char-1", Home: "s-1", Server: "s-2", Identity: "char-1@s-2", Exported: false, Value: 10, Revision: 4,
	}) {
		t.Fatalf("Character(char-1) after the import = %+v/%v, want it held by s-2", view, ok)
	}
	if value, ok := ledger.Value("char-1"); !ok || value != 10 {
		t.Fatalf("Value(char-1) = %d/%v, want the carried value", value, ok)
	}
	wantStrings(t, "ServerCharacters(s-1)", ledger.ServerCharacters("s-1"), nil)
	wantStrings(t, "ServerCharacters(s-2)", ledger.ServerCharacters("s-2"), []string{"char-1"})
	wantStrings(t, "ServerLeases(s-1)", ledger.ServerLeases("s-1"), []string{"char-1"})
	wantStrings(t, "ServerLeases(s-2)", ledger.ServerLeases("s-2"), []string{"char-1"})
	if view, ok := ledger.Server("s-1"); !ok || view != (impl.ServerView{Server: "s-1", Characters: 0, Leases: 1, Revision: 0}) {
		t.Fatalf("Server(s-1) after the import = %+v/%v, want the retained lease only", view, ok)
	}
	if view, ok := ledger.Lease("char-1", "s-2"); !ok || view != (impl.LeaseView{
		Character: "char-1", Server: "s-2", Generation: 1, Writes: 0, Value: 10, Active: true,
	}) {
		t.Fatalf("Lease(char-1, s-2) = %+v/%v, want the target lease seeded with the carried value", view, ok)
	}
	if view, ok := ledger.Migration("char-1"); !ok || view != (impl.MigrationView{
		Character: "char-1", From: "s-1", To: "s-2", Identity: "char-1@s-2", Generation: 1,
	}) {
		t.Fatalf("Migration(char-1) = %+v/%v, want the transfer record", view, ok)
	}
	if got := ledger.Migrations(); len(got) != 1 {
		t.Fatalf("Migrations() = %+v, want one record", got)
	}
	if got := ledger.Summary(); got != (impl.Summary{
		Characters: 1, Servers: 2, Leases: 2, Migrations: 1, Exported: 0, Sealed: 0, Revision: 4,
	}) {
		t.Fatalf("Summary() = %+v, want one character over two leases", got)
	}
	if err := ledger.Validate(); err != nil {
		t.Fatalf("Validate(): %v", err)
	}
}

func TestWriteOnRetainedSourceLease(t *testing.T) {
	ledger := newTransfer(t)
	registerServer(t, ledger, "s-1")
	registerServer(t, ledger, "s-2")
	createCharacter(t, ledger, "char-1", "s-1")
	writeValue(t, ledger, "char-1", "s-1", 10)
	exportCharacter(t, ledger, "char-1", "s-1")
	importCharacter(t, ledger, "char-1", "s-2")
	if view, ok := ledger.Lease("char-1", "s-1"); !ok || !view.Active || view.Generation != 1 {
		t.Fatalf("Lease(char-1, s-1) = %+v/%v, want the retained source lease still active", view, ok)
	}
	shadow := writeValue(t, ledger, "char-1", "s-1", 77)
	if shadow != (impl.WriteReceipt{
		Character: "char-1", Server: "s-1", Value: 77, Lease: 1, Scanned: shadow.Scanned, Revision: 5,
	}) {
		t.Fatalf("Write(char-1, s-1, 77) = %+v, want the retained lease updated at revision 5", shadow)
	}
	if value, ok := ledger.Value("char-1"); !ok || value != 10 {
		t.Fatalf("Value(char-1) after the source write = %d/%v, want the holding server's value", value, ok)
	}
	if view, ok := ledger.Lease("char-1", "s-1"); !ok || view.Value != 77 || view.Writes != 2 {
		t.Fatalf("Lease(char-1, s-1) = %+v/%v, want two writes ending at 77", view, ok)
	}
	target := writeValue(t, ledger, "char-1", "s-2", 5)
	if target.Value != 5 || target.Lease != 1 {
		t.Fatalf("Write(char-1, s-2, 5) = %+v, want the holding lease updated", target)
	}
	if value, ok := ledger.Value("char-1"); !ok || value != 5 {
		t.Fatalf("Value(char-1) after the target write = %d/%v, want 5", value, ok)
	}
	if view, ok := ledger.Lease("char-1", "s-1"); !ok || view.Value != 77 {
		t.Fatalf("Lease(char-1, s-1) = %+v/%v, want the source shadow untouched by the target write", view, ok)
	}
	if got := ledger.Stats().Writes; got != 4 {
		t.Fatalf("Stats().Writes = %d, want 4", got)
	}
	if err := ledger.Validate(); err != nil {
		t.Fatalf("Validate(): %v", err)
	}
}

func TestSealReportsResidentsAndMigrations(t *testing.T) {
	ledger := newTransfer(t)
	registerServer(t, ledger, "s-1")
	registerServer(t, ledger, "s-2")
	registerServer(t, ledger, "s-3")
	createCharacter(t, ledger, "char-1", "s-1")
	createCharacter(t, ledger, "char-2", "s-1")
	createCharacter(t, ledger, "char-3", "s-2")
	exportCharacter(t, ledger, "char-1", "s-1")
	importCharacter(t, ledger, "char-1", "s-2")
	report := sealServer(t, ledger, "s-1")
	if report != (impl.SealReport{Server: "s-1", Sealed: true, Residents: 1, Migrated: 1, Scanned: report.Scanned, Revision: 6}) {
		t.Fatalf("Seal(s-1) = %+v, want one resident and one migrated character", report)
	}
	if view, ok := ledger.Server("s-1"); !ok || !view.Sealed || view.Characters != 1 || view.Leases != 2 {
		t.Fatalf("Server(s-1) after the seal = %+v/%v, want it sealed with one resident", view, ok)
	}
	if view, ok := ledger.Server("s-2"); !ok || view.Sealed {
		t.Fatalf("Server(s-2) = %+v/%v, want it left open", view, ok)
	}
	if got := ledger.Stats().Seals; got != 1 {
		t.Fatalf("Stats().Seals = %d, want 1", got)
	}
	if got := ledger.Summary(); got != (impl.Summary{
		Characters: 3, Servers: 3, Leases: 4, Migrations: 1, Exported: 0, Sealed: 1, Revision: 6,
	}) {
		t.Fatalf("Summary() = %+v, want three characters over four leases", got)
	}
	created := createCharacter(t, ledger, "char-4", "s-3")
	if created.Revision != 7 {
		t.Fatalf("CreateCharacter after the seal = %+v, want revision 7", created)
	}
	if _, err := ledger.Seal("s-1"); !errors.Is(err, impl.ErrServerSealed) {
		t.Fatalf("repeated Seal = %v, want ErrServerSealed", err)
	}
	if _, err := ledger.Seal("s-9"); !errors.Is(err, impl.ErrUnknownServer) {
		t.Fatalf("Seal of an unknown server = %v, want ErrUnknownServer", err)
	}
	if err := ledger.Validate(); err != nil {
		t.Fatalf("Validate(): %v", err)
	}
}

func TestRejectUnknownAndDuplicateArguments(t *testing.T) {
	ledger := newTransfer(t)
	if err := ledger.RegisterServer(""); !errors.Is(err, impl.ErrArgument) {
		t.Fatalf("RegisterServer with an empty name = %v, want ErrArgument", err)
	}
	registerServer(t, ledger, "s-1")
	if err := ledger.RegisterServer("s-1"); !errors.Is(err, impl.ErrDuplicateServer) {
		t.Fatalf("repeated RegisterServer = %v, want ErrDuplicateServer", err)
	}
	if _, err := ledger.CreateCharacter("", "s-1"); !errors.Is(err, impl.ErrArgument) {
		t.Fatalf("CreateCharacter with an empty identifier = %v, want ErrArgument", err)
	}
	if _, err := ledger.CreateCharacter("char-1", ""); !errors.Is(err, impl.ErrArgument) {
		t.Fatalf("CreateCharacter with an empty server = %v, want ErrArgument", err)
	}
	if _, err := ledger.CreateCharacter("char-1", "s-9"); !errors.Is(err, impl.ErrUnknownServer) {
		t.Fatalf("CreateCharacter on an unknown server = %v, want ErrUnknownServer", err)
	}
	createCharacter(t, ledger, "char-1", "s-1")
	if _, err := ledger.CreateCharacter("char-1", "s-1"); !errors.Is(err, impl.ErrDuplicateCharacter) {
		t.Fatalf("repeated CreateCharacter = %v, want ErrDuplicateCharacter", err)
	}
	if _, err := ledger.Export("ghost", "s-1"); !errors.Is(err, impl.ErrUnknownCharacter) {
		t.Fatalf("Export of an unknown character = %v, want ErrUnknownCharacter", err)
	}
	if _, err := ledger.Import("ghost", "s-1"); !errors.Is(err, impl.ErrUnknownCharacter) {
		t.Fatalf("Import of an unknown character = %v, want ErrUnknownCharacter", err)
	}
	if got := ledger.Stats().Rejects; got != 7 {
		t.Fatalf("Stats().Rejects = %d, want 7", got)
	}
	if got := ledger.Generation(); got != 1 {
		t.Fatalf("Generation() = %d, want rejected calls to leave it at 1", got)
	}
	if err := ledger.Validate(); err != nil {
		t.Fatalf("Validate(): %v", err)
	}
}

func TestRejectInvalidTransferSteps(t *testing.T) {
	ledger := newTransfer(t)
	registerServer(t, ledger, "s-1")
	registerServer(t, ledger, "s-2")
	createCharacter(t, ledger, "char-1", "s-1")
	if _, err := ledger.Export("char-1", "s-2"); !errors.Is(err, impl.ErrNotResident) {
		t.Fatalf("Export from a foreign server = %v, want ErrNotResident", err)
	}
	if _, err := ledger.Import("char-1", "s-2"); !errors.Is(err, impl.ErrNotExported) {
		t.Fatalf("Import before the export = %v, want ErrNotExported", err)
	}
	exportCharacter(t, ledger, "char-1", "s-1")
	if _, err := ledger.Export("char-1", "s-1"); !errors.Is(err, impl.ErrAlreadyExported) {
		t.Fatalf("repeated Export = %v, want ErrAlreadyExported", err)
	}
	if _, err := ledger.Import("char-1", "s-1"); !errors.Is(err, impl.ErrSameServer) {
		t.Fatalf("Import onto the holding server = %v, want ErrSameServer", err)
	}
	if _, err := ledger.Import("char-1", "s-9"); !errors.Is(err, impl.ErrUnknownServer) {
		t.Fatalf("Import onto an unknown server = %v, want ErrUnknownServer", err)
	}
	if view, ok := ledger.Character("char-1"); !ok || !view.Exported || view.Server != "s-1" {
		t.Fatalf("Character(char-1) after the rejections = %+v/%v, want the export kept", view, ok)
	}
	if got := ledger.Stats().Rejects; got != 5 {
		t.Fatalf("Stats().Rejects = %d, want 5", got)
	}
	if got := ledger.Generation(); got != 2 {
		t.Fatalf("Generation() = %d, want 2", got)
	}
	if err := ledger.Validate(); err != nil {
		t.Fatalf("Validate(): %v", err)
	}
}

func TestRejectWriteWithoutActiveLease(t *testing.T) {
	ledger := newTransfer(t)
	registerServer(t, ledger, "s-1")
	registerServer(t, ledger, "s-2")
	createCharacter(t, ledger, "char-1", "s-1")
	if _, err := ledger.Write("char-1", "s-2", 1); !errors.Is(err, impl.ErrNotLeased) {
		t.Fatalf("Write on a server without a lease = %v, want ErrNotLeased", err)
	}
	if _, err := ledger.Write("char-1", "", 1); !errors.Is(err, impl.ErrArgument) {
		t.Fatalf("Write with an empty server = %v, want ErrArgument", err)
	}
	if _, err := ledger.Write("ghost", "s-1", 1); !errors.Is(err, impl.ErrUnknownCharacter) {
		t.Fatalf("Write for an unknown character = %v, want ErrUnknownCharacter", err)
	}
	if _, err := ledger.Write("char-1", "s-9", 1); !errors.Is(err, impl.ErrUnknownServer) {
		t.Fatalf("Write on an unknown server = %v, want ErrUnknownServer", err)
	}
	if value, ok := ledger.Value("char-1"); !ok || value != 0 {
		t.Fatalf("Value(char-1) = %d/%v, want the rejected writes to leave it at zero", value, ok)
	}
	wantStrings(t, "ServerLeases(s-2)", ledger.ServerLeases("s-2"), nil)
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

func TestCharacterServerAndLeaseQuotas(t *testing.T) {
	cfg := impl.Config{
		MaxCharacters: 3,
		MaxServers:    2,
		MaxLeases:     3,
		MaxScan:       16,
	}
	ledger := impl.NewServerTransfer(cfg)
	registerServer(t, ledger, "s-1")
	registerServer(t, ledger, "s-2")
	if err := ledger.RegisterServer("s-3"); !errors.Is(err, impl.ErrServerLimit) {
		t.Fatalf("RegisterServer past the server capacity = %v, want ErrServerLimit", err)
	}
	createCharacter(t, ledger, "char-1", "s-1")
	createCharacter(t, ledger, "char-2", "s-1")
	createCharacter(t, ledger, "char-3", "s-1")
	if _, err := ledger.CreateCharacter("char-4", "s-1"); !errors.Is(err, impl.ErrCharacterLimit) {
		t.Fatalf("CreateCharacter past the character capacity = %v, want ErrCharacterLimit", err)
	}
	exportCharacter(t, ledger, "char-1", "s-1")
	if _, err := ledger.Import("char-1", "s-2"); !errors.Is(err, impl.ErrLeaseLimit) {
		t.Fatalf("Import past the lease capacity = %v, want ErrLeaseLimit", err)
	}
	wider := cfg
	wider.MaxLeases = 4
	if err := ledger.Configure(wider); err != nil {
		t.Fatalf("Configure(%+v): %v", wider, err)
	}
	imported := importCharacter(t, ledger, "char-1", "s-2")
	if imported.Identity != "char-1@s-2" || imported.Generation != 1 {
		t.Fatalf("Import after the wider lease ceiling = %+v, want the new identity", imported)
	}
	stats := ledger.Stats()
	if stats.Rejects != 3 || stats.Imports != 1 || stats.Leases != 4 {
		t.Fatalf("Stats() = %+v, want one import over four leases and three rejections", stats)
	}
	if got := ledger.Config(); got != wider {
		t.Fatalf("Config() = %+v, want %+v", got, wider)
	}
	if err := ledger.Validate(); err != nil {
		t.Fatalf("Validate(): %v", err)
	}
}

func TestScanBudgetAndMigrationCount(t *testing.T) {
	ledger := newTransfer(t)
	registerServer(t, ledger, "s-1")
	registerServer(t, ledger, "s-2")
	for _, character := range []string{"char-1", "char-2", "char-3"} {
		created := createCharacter(t, ledger, character, "s-1")
		if created.Character != character {
			t.Fatalf("CreateCharacter(%s) = %+v, want the created character", character, created)
		}
		written := writeValue(t, ledger, character, "s-1", int64(len(character)))
		if written.Revision == 0 {
			t.Fatalf("Write(%s) = %+v, want a revision", character, written)
		}
	}
	for _, character := range []string{"char-1", "char-2", "char-3"} {
		exportCharacter(t, ledger, character, "s-1")
		importCharacter(t, ledger, character, "s-2")
	}
	report := sealServer(t, ledger, "s-1")
	if report.Residents != 0 || report.Migrated != 3 {
		t.Fatalf("Seal(s-1) = %+v, want the three migrated characters counted", report)
	}
	stats := ledger.Stats()
	if stats.Migrations != 3 || stats.Imports != 3 || stats.Exports != 3 || stats.Seals != 1 {
		t.Fatalf("Stats() = %+v, want three transfers over one seal", stats)
	}
	if stats.Scanned < 1 || stats.Scanned > ledger.Config().MaxScan {
		t.Fatalf("Stats().Scanned = %d, want between 1 and %d", stats.Scanned, ledger.Config().MaxScan)
	}
	if got := len(ledger.Migrations()); got != 3 {
		t.Fatalf("len(Migrations()) = %d, want 3", got)
	}
	if got := ledger.Summary(); got != (impl.Summary{
		Characters: 3, Servers: 2, Leases: 6, Migrations: 3, Exported: 0, Sealed: 1, Revision: 13,
	}) {
		t.Fatalf("Summary() = %+v, want six leases after three transfers", got)
	}
	if err := ledger.Validate(); err != nil {
		t.Fatalf("Validate(): %v", err)
	}
}

func TestSnapshotRoundTripKeepsLedger(t *testing.T) {
	source := newTransfer(t)
	registerServer(t, source, "s-1")
	registerServer(t, source, "s-2")
	createCharacter(t, source, "char-1", "s-1")
	writeValue(t, source, "char-1", "s-1", 10)
	createCharacter(t, source, "char-2", "s-1")
	writeValue(t, source, "char-2", "s-1", 20)
	exportCharacter(t, source, "char-1", "s-1")
	importCharacter(t, source, "char-1", "s-2")
	data, err := source.Snapshot()
	if err != nil {
		t.Fatalf("Snapshot: %v", err)
	}
	if len(data) < 2 {
		t.Fatalf("Snapshot returned %d bytes, want a complete payload", len(data))
	}
	fresh := impl.NewServerTransfer(impl.Config{
		MaxCharacters: 20,
		MaxServers:    10,
		MaxLeases:     30,
		MaxScan:       64,
	})
	if err := fresh.Restore(data); err != nil {
		t.Fatalf("Restore: %v", err)
	}
	if got := fresh.Config(); got != testTransferConfig() {
		t.Fatalf("Config() after restore = %+v, want the snapshot bounds %+v", got, testTransferConfig())
	}
	if got := fresh.Generation(); got != source.Generation() {
		t.Fatalf("Generation() after restore = %d, want %d", got, source.Generation())
	}
	if view, ok := fresh.Character("char-1"); !ok || view != (impl.CharacterView{
		Character: "char-1", Home: "s-1", Server: "s-2", Identity: "char-1@s-2", Exported: false, Value: 10, Revision: 6,
	}) {
		t.Fatalf("Character(char-1) after restore = %+v/%v, want the migrated character", view, ok)
	}
	if view, ok := fresh.Lease("char-1", "s-1"); !ok || !view.Active || view.Value != 10 {
		t.Fatalf("Lease(char-1, s-1) after restore = %+v/%v, want the retained source lease", view, ok)
	}
	if view, ok := fresh.Lease("char-1", "s-2"); !ok || view.Generation != 1 || view.Value != 10 {
		t.Fatalf("Lease(char-1, s-2) after restore = %+v/%v, want the target lease", view, ok)
	}
	wantStrings(t, "ServerCharacters(s-1)", fresh.ServerCharacters("s-1"), []string{"char-2"})
	wantStrings(t, "ServerLeases(s-2)", fresh.ServerLeases("s-2"), []string{"char-1"})
	if view, ok := fresh.Migration("char-1"); !ok || view.To != "s-2" {
		t.Fatalf("Migration(char-1) after restore = %+v/%v, want the transfer record", view, ok)
	}
	written := writeValue(t, fresh, "char-1", "s-2", 33)
	if written.Value != 33 || written.Revision != fresh.Generation() {
		t.Fatalf("Write after restore = %+v, want the ledger usable again", written)
	}
	if value, ok := fresh.Value("char-1"); !ok || value != 33 {
		t.Fatalf("Value(char-1) after restore and one write = %d/%v, want 33", value, ok)
	}
	if got := fresh.Stats().Restores; got != 1 {
		t.Fatalf("Stats().Restores = %d, want 1", got)
	}
	if err := fresh.Validate(); err != nil {
		t.Fatalf("Validate(): %v", err)
	}
}

func TestRejectMalformedSnapshots(t *testing.T) {
	source := newTransfer(t)
	registerServer(t, source, "s-1")
	createCharacter(t, source, "char-1", "s-1")
	writeValue(t, source, "char-1", "s-1", 9)
	data, err := source.Snapshot()
	if err != nil {
		t.Fatalf("Snapshot: %v", err)
	}
	fresh := newTransfer(t)
	if err := fresh.Restore(data); err != nil {
		t.Fatalf("Restore: %v", err)
	}
	if value, ok := fresh.Value("char-1"); !ok || value != 9 {
		t.Fatalf("Value(char-1) after restore = %d/%v, want 9", value, ok)
	}
	revision := fresh.Generation()
	for i, payload := range [][]byte{nil, []byte("not-a-transfer-snapshot"), data[:len(data)/2]} {
		if err := fresh.Restore(payload); !errors.Is(err, impl.ErrSnapshot) {
			t.Fatalf("Restore(payload %d, %d bytes) = %v, want ErrSnapshot", i, len(payload), err)
		}
		if value, ok := fresh.Value("char-1"); !ok || value != 9 {
			t.Fatalf("Value(char-1) after rejected payload %d = %d/%v, want it unchanged", i, value, ok)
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

func TestParallelImportsOnDistinctCharacters(t *testing.T) {
	ledger := newTransfer(t)
	registerServer(t, ledger, "s-1")
	registerServer(t, ledger, "s-2")
	characters := []string{"char-1", "char-2", "char-3", "char-4"}
	for _, character := range characters {
		createCharacter(t, ledger, character, "s-1")
		exportCharacter(t, ledger, character, "s-1")
	}
	var wg sync.WaitGroup
	failures := make(chan error, len(characters))
	for _, character := range characters {
		wg.Add(1)
		go func(character string) {
			defer wg.Done()
			if _, err := ledger.Import(character, "s-2"); err != nil {
				failures <- err
			}
		}(character)
	}
	wg.Wait()
	close(failures)
	for err := range failures {
		t.Fatalf("Import: %v", err)
	}
	for _, character := range characters {
		view, ok := ledger.Character(character)
		if !ok || view.Server != "s-2" || view.Identity != character+"@s-2" {
			t.Fatalf("Character(%s) = %+v/%v, want it held by s-2 under the new identity", character, view, ok)
		}
	}
	wantStrings(t, "ServerCharacters(s-2)", ledger.ServerCharacters("s-2"), characters)
	wantStrings(t, "ServerCharacters(s-1)", ledger.ServerCharacters("s-1"), nil)
	if got := len(ledger.Migrations()); got != len(characters) {
		t.Fatalf("len(Migrations()) = %d, want %d", got, len(characters))
	}
	stats := ledger.Stats()
	if stats.Imports != int64(len(characters)) || stats.Rejects != 0 || stats.Leases != 8 {
		t.Fatalf("Stats() = %+v, want four imports over eight leases", stats)
	}
	if err := ledger.Validate(); err != nil {
		t.Fatalf("Validate(): %v", err)
	}
}
